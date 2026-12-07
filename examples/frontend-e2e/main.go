package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/loykin/piper/internal/store/controlstore"
	"github.com/loykin/piper/internal/store/execstore"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	piper "github.com/loykin/piper"
	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/pipeline/worker/agent"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/store"
)

const (
	bucket   = "piper-frontend-e2e"
	volumeID = "frontend-e2e-volume"
)

func main() {
	if len(os.Args) >= 3 && os.Args[1] == "agent" && os.Args[2] == "exec" {
		os.Exit(runAgentExec(os.Args[3:]))
	}

	addr := flag.String("addr", "127.0.0.1:18080", "HTTP listen address (UI and /api)")
	workloadAddr := flag.String("workload-addr", "127.0.0.1:18081", "workload listener address (/metrics, /health)")
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	tmpDir, err := os.MkdirTemp("", "piper-frontend-e2e-*")
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	s3URL, s3Client, stopS3, err := startFakeS3(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer stopS3()

	// Seed the e2e project in both planes' databases (the directory entry
	// and the Local Member's own row) and its workspace volume, then let
	// piper.New reopen the same files.
	db := piper.DBConfig{
		Control:   piper.DatabaseConfig{Path: filepath.Join(tmpDir, "control.db")},
		Execution: piper.DatabaseConfig{Path: filepath.Join(tmpDir, "execution.db")},
	}
	control, err := controlstore.Open(store.DBConfig{Path: db.Control.Path})
	if err != nil {
		log.Fatal(err)
	}
	if err := control.Directory.Create(ctx, &project.Project{
		ID:            e2eProjectID,
		Name:          "E2E",
		Description:   "Frontend E2E project",
		OwnerMemberID: project.LocalMemberID,
	}); err != nil {
		log.Fatal(err)
	}
	_ = control.Close()
	repos, err := execstore.Open(store.DBConfig{Path: db.Execution.Path})
	if err != nil {
		log.Fatal(err)
	}

	workspace, err := filepath.Abs("examples/frontend-e2e/workspace")
	if err != nil {
		log.Fatal(err)
	}
	now := time.Now().UTC()
	if err := repos.Project.Create(ctx, e2eProjectID); err != nil {
		log.Fatal(err)
	}
	if err := repos.NotebookVolume.Create(ctx, &notebook.NotebookVolume{
		ProjectID: e2eProjectID,
		ID:        volumeID,
		Label:     "Frontend E2E Workspace",
		WorkDir:   workspace,
		Status:    notebook.VolumeStatusReleased,
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		log.Fatal(err)
	}
	_ = repos.Close()

	p, err := piper.New(piper.Config{
		DB:        db,
		OutputDir: filepath.Join(tmpDir, "server-outputs"),
		Auth:      piper.AuthConfig{Trusted: true},
		Storage:   piper.StorageConfig{URL: s3URL},
		Server:    piper.ServerConfig{AllowInsecureDevKey: true},
		Runtime: piper.RuntimeConfig{
			Type:         piper.RuntimeBaremetal,
			WorkloadAddr: *workloadAddr,
			Baremetal:    piper.BaremetalRuntimeConfig{MetaDir: filepath.Join(tmpDir, "worker-meta"), Concurrency: 4},
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = p.Close() }()

	masterURL := "http://" + *addr
	extra := e2eHandler(s3Client)
	go func() {
		if err := p.Serve(ctx, piper.ServeOption{Addr: *addr, Extra: extra}); err != nil {
			log.Printf("server stopped: %v", err)
			cancel()
		}
	}()

	if err := waitHTTP(ctx, masterURL+"/health"); err != nil {
		log.Fatal(err)
	}

	// Create the default e2e project so that project-scoped API calls work.
	if err := createE2EProject(masterURL); err != nil {
		log.Fatalf("create e2e project: %v", err)
	}

	fmt.Printf("FRONTEND_E2E_URL=%s\n", masterURL)
	<-ctx.Done()
}

// storageBroken is toggled by the /e2e/storage/break and /e2e/storage/fix
// test-only routes below, so a Playwright spec can exercise the frontend's
// "storage backend unreachable" error-state handling (see
// frontend/e2e/storage-error.spec.ts) against a real backend/browser
// instead of mocking the HTTP layer. While set, the fake S3 server answers
// every request with 500 — this reproduces a real backend outage (a broken
// connection surfaces to Piper's own uploads routes as a request
// failure, same as it would against a genuinely unreachable S3/MinIO
// endpoint) without tearing down and having to recreate the listener.
var storageBroken atomic.Bool

func startFakeS3(ctx context.Context) (string, *s3.Client, func(), error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, nil, err
	}
	fakeS3 := gofakes3.New(s3mem.New()).Server()
	breakable := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if storageBroken.Load() {
			http.Error(w, "e2e: storage backend intentionally broken", http.StatusInternalServerError)
			return
		}
		fakeS3.ServeHTTP(w, r)
	})
	server := &http.Server{Handler: breakable}
	go func() { _ = server.Serve(listener) }()

	endpoint := "http://" + listener.Addr().String()
	cfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion("us-east-1"),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")),
	)
	if err != nil {
		_ = listener.Close()
		return "", nil, nil, err
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = true
	})
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)}); err != nil {
		_ = listener.Close()
		return "", nil, nil, err
	}

	storageURL := fmt.Sprintf(
		"s3://%s?endpoint=%s&s3ForcePathStyle=true&accessKey=test&secretKey=test",
		bucket, endpoint,
	)
	stop := func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}
	return storageURL, client, stop, nil
}

const e2eProjectID = "e2e"

func createE2EProject(masterURL string) error {
	body, _ := json.Marshal(map[string]any{"id": e2eProjectID, "name": "E2E"})
	resp, err := http.Post(masterURL+"/api/projects", "application/json",
		io.NopCloser(bytes.NewReader(body)))
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusConflict {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("status %d: %s", resp.StatusCode, b)
	}
	return nil
}

func e2eHandler(client *s3.Client) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/e2e/ready":
			w.WriteHeader(http.StatusNoContent)
		case "/e2e/storage/break":
			storageBroken.Store(true)
			w.WriteHeader(http.StatusNoContent)
		case "/e2e/storage/fix":
			storageBroken.Store(false)
			w.WriteHeader(http.StatusNoContent)
		case "/e2e/objects":
			out, err := client.ListObjectsV2(r.Context(), &s3.ListObjectsV2Input{
				Bucket: aws.String(bucket),
				Prefix: aws.String(r.URL.Query().Get("prefix")),
			})
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			keys := make([]string, 0, len(out.Contents))
			for _, object := range out.Contents {
				keys = append(keys, aws.ToString(object.Key))
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(keys)
		case "/e2e/object":
			out, err := client.GetObject(r.Context(), &s3.GetObjectInput{
				Bucket: aws.String(bucket),
				Key:    aws.String(r.URL.Query().Get("key")),
			})
			if err != nil {
				http.Error(w, err.Error(), http.StatusNotFound)
				return
			}
			defer func() { _ = out.Body.Close() }()
			_, _ = io.Copy(w, out.Body)
		}
	})
}

func waitHTTP(ctx context.Context, url string) error {
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func runAgentExec(args []string) int {
	var (
		taskFile   string
		outputDir  string
		inputDir   string
		resultFile string
	)
	fs := flag.NewFlagSet("agent exec", flag.ContinueOnError)
	fs.StringVar(&taskFile, "task-file", "", "")
	fs.StringVar(&outputDir, "output-dir", "", "")
	fs.StringVar(&inputDir, "input-dir", "", "")
	fs.StringVar(&resultFile, "result-file", "", "")
	if err := fs.Parse(args); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "agent exec parse flags: %v\n", err)
		return 1
	}

	if len(fs.Args()) != 0 {
		_, _ = fmt.Fprintf(os.Stderr, "agent exec unexpected args: %v\n", fs.Args())
		return 1
	}
	task, err := agent.DecodeTaskFile(taskFile)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "agent exec decode task: %v\n", err)
		return 1
	}
	runner, err := agent.New(agent.Config{
		Access:    task.Access,
		OutputDir: outputDir,
		InputDir:  inputDir,
	})
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "agent exec runner init: %v\n", err)
		return 1
	}
	// See cmd/piper/commands/agent.go for why this needs a SIGTERM handler:
	// without it, the baremetal driver's Stop()/cancelRun/timeout signal
	// kills this process before its child (its own process group) can be
	// cleaned up by internal/pipeline/executor/command.go's ctx.Done() branch.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	result := runner.Run(ctx, task)
	if err := agent.DeliverResult(result, resultFile); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "agent exec deliver result: %v\n", err)
		return 1
	}
	return 0
}
