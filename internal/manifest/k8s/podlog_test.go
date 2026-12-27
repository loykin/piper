package k8s

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"

	"github.com/loykin/piper/internal/workloadlog"
	"github.com/loykin/piper/internal/workloadlog/logtest"
)

func podLogClient(t *testing.T, handler http.HandlerFunc) kubernetes.Interface {
	t.Helper()
	api := httptest.NewServer(handler)
	t.Cleanup(api.Close)
	client, err := kubernetes.NewForConfig(&rest.Config{Host: api.URL})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func testPod(uid string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "p-0", UID: types.UID(uid)}}
}

// serveKept answers like the kubelet: a line's time only at its start, and
// sinceTime in whole seconds.
func serveKept(log *logtest.KeptLog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("timestamps") != "true" {
			http.Error(w, "asked for no timestamps", http.StatusInternalServerError)
			return
		}
		since, _ := time.Parse(time.RFC3339, q.Get("sinceTime"))
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		buf := bufio.NewWriter(w)
		_, _ = buf.WriteString("failed to create fsnotify watcher: too many open files\n") // the kubelet's own words
		log.Send(since, q.Get("follow") == "true", func(rec logtest.Record) error {
			if err := r.Context().Err(); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(buf, "%s %s", rec.Ts.Format(time.RFC3339Nano), rec.Text)
			if err := buf.Flush(); err != nil {
				return err
			}
			return http.NewResponseController(w).Flush()
		})
	}
}

func TestReadPodLogContract(t *testing.T) {
	logtest.RunContract(t, func(t *testing.T) logtest.Workload {
		log := logtest.NewKeptLog()
		client := podLogClient(t, serveKept(log))
		return logtest.Workload{Print: log.Print, Break: log.Break, End: log.End,
			Read: func(ctx context.Context, cursor string, follow bool, emit func(workloadlog.Line) error) error {
				return ReadPodLog(ctx, client, testPod("a"), "c", cursor, follow, emit)
			}}
	})
}

// A pod that replaced the cursor's one is read from its first line, also when
// it has the same name.
func TestReadPodLogStartsAReplacedPodAtItsFirstLine(t *testing.T) {
	log := logtest.NewKeptLog()
	log.Print("one\ntwo\n")
	client := podLogClient(t, serveKept(log))
	cursor, n := "", 0
	emit := func(l workloadlog.Line) error { cursor, n = l.Cursor, n+1; return nil }
	for i, uid := range []string{"a", "b"} {
		if err := ReadPodLog(t.Context(), client, testPod(uid), "c", cursor, false, emit); err != nil {
			t.Fatal(err)
		}
		if n != 2*(i+1) {
			t.Fatalf("%d lines after pod %s, want both of its lines", n, uid)
		}
	}
}

func TestReadPodLogOfAContainerThatHasNotStarted(t *testing.T) {
	for status, want := range map[int]bool{http.StatusBadRequest: true, http.StatusNotFound: true, http.StatusInternalServerError: false} {
		client := podLogClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":%q,"code":%d}`,
				map[int]string{400: "BadRequest", 404: "NotFound", 500: "InternalError"}[status], status)
		})
		err := ReadPodLog(t.Context(), client, testPod("a"), "c", "", true, func(workloadlog.Line) error { return errors.New("a line") })
		if (err == nil) != want {
			t.Errorf("status %d: err = %v", status, err)
		}
	}
}

func TestNewestPod(t *testing.T) {
	pod := func(name, app string, at int64) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: name, Labels: map[string]string{"app": app}, CreationTimestamp: metav1.Unix(at, 0)}}
	}
	client := fake.NewSimpleClientset(pod("old", "a", 1), pod("new", "a", 3), pod("mid", "a", 2), pod("other", "b", 9))
	for app, want := range map[string]string{"a": "new", "none": ""} {
		got, err := NewestPod(t.Context(), client, "ns", &metav1.LabelSelector{MatchLabels: map[string]string{"app": app}})
		if err != nil {
			t.Fatal(err)
		}
		if (got == nil) != (want == "") || got != nil && got.Name != want {
			t.Errorf("%s: pod = %v, want %q", app, got, want)
		}
	}
}
