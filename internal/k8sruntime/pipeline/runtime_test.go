package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/loykin/piper/internal/access"
	"github.com/loykin/piper/internal/manifest"
	k8smanifest "github.com/loykin/piper/internal/manifest/k8s"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/worker/agent"
	"github.com/loykin/piper/internal/proto"
)

func mustNew(t *testing.T, cfg Config) *Runtime {
	t.Helper()
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestPipelineDispatchCreatesJob(t *testing.T) {
	client := fake.NewSimpleClientset()
	a := mustNew(t, Config{
		PrepareStep: func(_ context.Context, task *proto.Task) (access.StepPlan, error) {
			return access.StepPlan{
				Access:    access.Access{StorageURL: "http://piper:8080/store", Token: "ppt1." + task.ProjectID + ".mac"},
				InputDir:  access.ContainerInputDir,
				OutputDir: access.ContainerOutputDir,
			}, nil
		},
		K8s: K8sConfig{
			Client:     client,
			Namespaces: []string{"runs", "run-placement"},
			AgentImage: "piper:test",
		},
	})
	pl := pipeline.Pipeline{}
	pl.Spec.Defaults = &pipeline.PipelineDefaults{
		Driver: manifest.DriverSpec{
			K8s: &manifest.DriverK8sSpec{
				Image:     "python:3.12",
				Namespace: "run-placement",
			},
		},
	}
	step := pipeline.Step{Name: "train"}
	step.Run.Command = []string{"python", "train.py"}
	stepJSON, _ := json.Marshal(step)
	pipelineJSON, _ := json.Marshal(pl)

	if err := a.Dispatch(&proto.Task{
		ProjectID: "proj-a",
		ID:        "run-1:train",
		RunID:     "run-1",
		StepName:  "train",
		Env:       []string{"PIPER_GIT_TOKEN=test-token"},
		Step:      stepJSON,
		Pipeline:  pipelineJSON,
	}); err != nil {
		t.Fatalf("Dispatch returned error: %v", err)
	}
	if err := a.Close(context.Background()); err != nil { // the Job is being created
		t.Fatal(err)
	}
	jobs, err := client.BatchV1().Jobs("run-placement").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list jobs: %v", err)
	}
	if len(jobs.Items) != 1 {
		t.Fatalf("jobs = %d, want 1", len(jobs.Items))
	}
	if jobs.Items[0].Spec.Template.Spec.InitContainers[0].Image != "piper:test" {
		t.Fatalf("agent image = %q", jobs.Items[0].Spec.Template.Spec.InitContainers[0].Image)
	}
	// The planned access and the task env ride only in the per-task Secret,
	// never on argv or in the container's env.
	container := jobs.Items[0].Spec.Template.Spec.Containers[0]
	if len(container.Env) != 0 {
		t.Fatalf("job env = %#v", container.Env)
	}
	for _, want := range []string{"--task-file=/piper-task/task.json", "--result-file=/dev/termination-log"} {
		if !slices.Contains(container.Args, want) {
			t.Fatalf("job args missing %q: %v", want, container.Args)
		}
	}
	for _, arg := range container.Args {
		if strings.Contains(arg, "ppt1.") || strings.Contains(arg, "/store") || strings.Contains(arg, "test-token") {
			t.Fatalf("job args carry store access or task env: %v", container.Args)
		}
	}
	secrets, err := client.CoreV1().Secrets("run-placement").List(context.Background(), metav1.ListOptions{})
	if err != nil || len(secrets.Items) != 1 {
		t.Fatalf("task secrets = %v, %v", secrets, err)
	}
	var stored proto.Task
	for _, data := range secrets.Items[0].Data {
		if err := json.Unmarshal(data, &stored); err != nil {
			t.Fatal(err)
		}
	}
	for _, data := range secrets.Items[0].StringData {
		if err := json.Unmarshal([]byte(data), &stored); err != nil {
			t.Fatal(err)
		}
	}
	if stored.Access.Token != "ppt1.proj-a.mac" || stored.Access.StorageURL != "http://piper:8080/store" {
		t.Fatalf("task file access = %+v", stored.Access)
	}
	if !slices.Contains(stored.Env, "PIPER_GIT_TOKEN=test-token") {
		t.Fatalf("task file env = %v", stored.Env)
	}
}

func TestPipelineCancelDeletesJobs(t *testing.T) {
	client := fake.NewSimpleClientset(&batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "job-1",
			Namespace: "runs",
			Labels: map[string]string{
				"piper.io/run-id": "run-1",
			},
		},
	})
	a := mustNew(t, Config{K8s: K8sConfig{Client: client, Namespaces: []string{"runs"}}})

	if err := a.CancelRun(context.Background(), "run-1"); err != nil {
		t.Fatalf("CancelRun returned error: %v", err)
	}
	jobs, err := client.BatchV1().Jobs("runs").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list jobs: %v", err)
	}
	if len(jobs.Items) != 0 {
		t.Fatalf("jobs = %d, want 0", len(jobs.Items))
	}
}

// A step that is slow to start holds up neither another step nor a cancel. A
// cancel meanwhile finds no Job yet, so the Job is deleted once it is there,
// and nothing is reported.
func TestCancelWhileJobIsCreated(t *testing.T) {
	client := fake.NewSimpleClientset()
	release := make(chan struct{})
	creating := make(chan struct{}, 2)
	a := mustNew(t, Config{
		RuntimeID: "k8s",
		PrepareStep: func(context.Context, *proto.Task) (access.StepPlan, error) {
			creating <- struct{}{}
			<-release
			return access.StepPlan{InputDir: access.ContainerInputDir, OutputDir: access.ContainerOutputDir}, nil
		},
		K8s:          K8sConfig{Client: client, Namespaces: []string{"runs"}},
		ReportResult: func(result proto.TaskResult) error { t.Errorf("reported %+v", result); return nil },
	})
	step := pipeline.Step{Name: "train", Driver: manifest.DriverSpec{K8s: &manifest.DriverK8sSpec{Image: "python:3.12", Namespace: "runs"}}}
	stepJSON, _ := json.Marshal(step)
	for _, run := range []string{"run-1", "run-2"} {
		if err := a.Dispatch(&proto.Task{ID: run + ":train", RunID: run, StepName: "train", Attempt: 1, Step: stepJSON}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		select {
		case <-creating:
		case <-time.After(5 * time.Second):
			t.Fatal("a slow start held up another step")
		}
	}
	if err := a.CancelRun(context.Background(), "run-1"); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := a.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	jobs, err := client.BatchV1().Jobs("runs").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs.Items) != 1 || jobs.Items[0].Labels["piper.io/run-id"] != "run-2" {
		t.Fatalf("jobs = %+v, want only run-2's", jobs.Items)
	}
}

// A step whose Job is gone, or in a namespace no longer configured, fails.
func TestResumeReportsMissingJob(t *testing.T) {
	for namespace, want := range map[string]string{
		"runs":    "k8s job disappeared before reporting completion",
		"dropped": `k8s pipeline runtime: namespace "dropped" is not in the allowed list`,
	} {
		t.Run(namespace, func(t *testing.T) {
			reported := make(chan proto.TaskResult, 1)
			a := mustNew(t, Config{
				RuntimeID:    "k8s",
				K8s:          K8sConfig{Client: fake.NewSimpleClientset(), Namespaces: []string{"runs"}},
				ReportResult: func(result proto.TaskResult) error { reported <- result; return nil },
			})
			step := pipeline.Step{Name: "train", Driver: manifest.DriverSpec{K8s: &manifest.DriverK8sSpec{Namespace: namespace}}}
			stepJSON, _ := json.Marshal(step)
			a.Resume(&proto.Task{ID: "run-1:train", RunID: "run-1", StepName: "train", Attempt: 2, Step: stepJSON})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go a.Observe(ctx)
			select {
			case got := <-reported:
				if got.TaskID != "run-1:train" || got.Attempt != 2 || got.Status != proto.TaskStatusFailed || got.Error != want {
					t.Fatalf("result = %+v", got)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("nothing was reported")
			}
		})
	}
}

// A step ends only when the API says so: while the Jobs or the result cannot
// be read, it is looked at again, and its result is reported once.
func TestCollectWaitsForTheAPI(t *testing.T) {
	for _, down := range []string{"jobs", "pods"} {
		t.Run(down, func(t *testing.T) {
			var reported []proto.TaskResult
			result, err := agent.WriteAgentResult(proto.TaskResult{Status: proto.TaskStatusDone})
			if err != nil {
				t.Fatal(err)
			}
			const key = "k8s-run-1-train-a1"
			client := fake.NewSimpleClientset(
				&batchv1.Job{
					ObjectMeta: metav1.ObjectMeta{Name: key, Namespace: "runs", Labels: map[string]string{k8smanifest.LabelManagedBy: k8smanifest.ManagedByPiper}},
					Status:     batchv1.JobStatus{Succeeded: 1},
				},
				&corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{Name: "pod", Namespace: "runs", Labels: map[string]string{"job-name": key}},
					Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
						State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Message: string(result)}},
					}}},
				})
			unreachable := true
			client.PrependReactor("list", down, func(k8stesting.Action) (bool, runtime.Object, error) {
				return unreachable, nil, errors.New("api unreachable")
			})
			a := mustNew(t, Config{
				RuntimeID:    "k8s",
				K8s:          K8sConfig{Client: client, Namespaces: []string{"runs"}},
				ReportResult: func(result proto.TaskResult) error { reported = append(reported, result); return nil },
			})
			step := pipeline.Step{Name: "train", Driver: manifest.DriverSpec{K8s: &manifest.DriverK8sSpec{Namespace: "runs"}}}
			stepJSON, _ := json.Marshal(step)
			a.Resume(&proto.Task{ID: "run-1:train", RunID: "run-1", StepName: "train", Attempt: 1, Step: stepJSON})

			a.collect(context.Background())
			if len(reported) != 0 {
				t.Fatalf("reported %+v although the API did not answer", reported)
			}
			unreachable = false
			a.collect(context.Background())
			a.collect(context.Background())
			if len(reported) != 1 || reported[0].TaskID != "run-1:train" || reported[0].Attempt != 1 || reported[0].Status != proto.TaskStatusDone {
				t.Fatalf("reported = %+v, want one done result", reported)
			}
		})
	}
}

func TestNewRejectsUnsafeTTL(t *testing.T) {
	ttl := int32(10)
	if _, err := New(Config{K8s: K8sConfig{Client: fake.NewSimpleClientset(), TTLAfterFinished: &ttl}}); err == nil {
		t.Fatal("expected short TTL to be rejected")
	}
}

type recordingSink struct {
	mu    sync.Mutex
	lines []string
}

func (s *recordingSink) Append(_, _, _, line string, _ time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = append(s.lines, line)
}

func (s *recordingSink) Stop() {}

func (s *recordingSink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.lines)
}

// A follow stream opened on a just-created pod can succeed with an empty body
// and end at once; streamJobLogs must wait for a started container instead of
// returning with nothing, which lost every log line of a short Job.
func TestStreamJobLogsWaitsForStartedContainer(t *testing.T) {
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: "job-a-pod", Namespace: "runs", Labels: map[string]string{"job-name": "job-a"},
	}}
	client := fake.NewSimpleClientset(pod)
	sink := &recordingSink{}
	task := &proto.Task{RunID: "run-1", StepName: "step"}
	done := make(chan struct{})
	go func() {
		streamJobLogs(context.Background(), client, "runs", "job-a", task, sink)
		close(done)
	}()

	time.Sleep(700 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("streamJobLogs returned before the container started")
	default:
	}
	for _, action := range client.Actions() {
		if action.GetSubresource() == "log" {
			t.Fatal("opened a log stream before the container started")
		}
	}

	pod.Status.ContainerStatuses = []corev1.ContainerStatus{{
		Name: "step", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{}},
	}}
	if _, err := client.CoreV1().Pods("runs").UpdateStatus(context.Background(), pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("streamJobLogs did not finish after the container terminated")
	}
	if sink.count() == 0 {
		t.Fatal("no log lines were streamed after the container started")
	}
}
