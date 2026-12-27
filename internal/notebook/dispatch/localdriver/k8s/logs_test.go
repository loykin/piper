package k8sdriver

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"

	"github.com/loykin/piper/internal/logsink"
	"github.com/loykin/piper/internal/notebook"
)

type logStoreFunc func(logsink.LogBatch) error

func (f logStoreFunc) AppendLog(b logsink.LogBatch) error { return f(b) }

// The server prints its start arguments, so its token must not reach the
// stored log. The driver that reads the log is not the one that started the
// server, as after a restart of Piper.
func TestNotebookLogHasNoToken(t *testing.T) {
	withPrepare := testSpec("proj", "nb")
	withPrepare.Spec.Prepare = &notebook.NotebookPrepareSpec{Steps: []notebook.NotebookPrepareStep{
		{Type: notebook.PrepareStepCommand, Command: []string{"echo", "it's ready"}},
	}}
	for name, spec := range map[string]notebook.Notebook{"args": testSpec("proj", "nb"), "launch script": withPrepare} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			client := fake.NewSimpleClientset()
			starter, _ := newTestDriver(t, client, time.Hour)
			server, err := starter.Start(ctx, spec, &notebook.NotebookVolume{ID: "vol-1"}, "")
			if err != nil {
				t.Fatal(err)
			}
			sts, err := client.AppsV1().StatefulSets("nb-ns").Get(ctx, notebookWorkloadName("proj", "nb"), metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}

			// The fake client's pod log is a fixed text.
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/pods/"+sts.Name+"-0/log") {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusNotFound)
					_, _ = fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`)
					return
				}
				_, _ = fmt.Fprintf(w, "started with %s\n", server.Token)
			}))
			defer api.Close()
			real, err := kubernetes.NewForConfig(&rest.Config{Host: api.URL})
			if err != nil {
				t.Fatal(err)
			}
			reader, _ := newTestDriver(t, real, time.Hour)
			stored := make(chan logsink.LogBatch, 1)
			reader.cfg.LogStore = logStoreFunc(func(b logsink.LogBatch) error {
				stored <- b
				return nil
			})
			reader.ensureNotebookLogStream(context.WithoutCancel(ctx), "proj", "nb", sts)
			select {
			case b := <-stored:
				if len(b.Lines) != 1 || b.Lines[0].Text != "started with [REDACTED]" || b.RunID != logsink.NotebookRunID("nb") {
					t.Fatalf("stored = %+v, want the token redacted", b)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no log line was stored")
			}
		})
	}
}
