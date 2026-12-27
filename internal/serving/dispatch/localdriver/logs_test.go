package localdriver

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/workloadlog"
)

const secretYAML = "spec: {options: {env: [{name: PASSWORD, value: x}]}}"

func resolveSecret(context.Context, string, []manifest.EnvVar) ([]string, error) {
	return []string{"PASSWORD=hunter2-secret"}, nil
}

// The backend hands out what the service printed; the driver hides the values of
// its env, and shows nothing when it cannot tell them.
func TestServiceLogHidesEnv(t *testing.T) {
	d, _ := newTestDriver(t, &fakeRuntime{printed: []string{"logging in with hunter2-secret", "ready"}}, time.Second)
	d.cfg.EnvResolver = resolveSecret
	svc := &serving.Service{ProjectID: "proj", Name: "svc", YAML: secretYAML}
	var got []string
	emit := func(l workloadlog.Line) error { got = append(got, l.Text); return nil }
	if err := d.Logs(t.Context(), svc, "", false, emit); err != nil {
		t.Fatal(err)
	}
	if want := []string{"logging in with [REDACTED]", "ready"}; !slices.Equal(got, want) {
		t.Fatalf("log = %q, want %q", got, want)
	}

	got = nil
	d.cfg.EnvResolver = func(context.Context, string, []manifest.EnvVar) ([]string, error) {
		return nil, errors.New("credential is gone")
	}
	if err := d.Logs(t.Context(), svc, "", false, emit); err == nil || len(got) != 0 {
		t.Fatalf("log = %q, err = %v; want no line and the error", got, err)
	}
}

// A failure's reason has the last line the service printed, without the values of
// its env: handed over by the backend at the exit, read from the log when the
// service runs but does not answer.
func TestFailureReasonHasTheLastLine(t *testing.T) {
	spec := testSpec("proj", "svc", 8080)
	spec.Spec.Options.Env = []manifest.EnvVar{{Name: "PASSWORD", Value: "x"}}
	for name, timeout := range map[string]time.Duration{"exit": time.Minute, "no answer": 50 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			rt := &fakeRuntime{printed: []string{"starting", "cannot log in with hunter2-secret", " "}}
			d, _ := newTestDriver(t, rt, timeout)
			d.cfg.EnvResolver = resolveSecret
			reasons := make(chan string, 4)
			d.cfg.ReportStatus = func(_, _, _, reason, _ string) error { reasons <- reason; return nil }
			stopped := make(chan struct{}, 4)
			rt.onStop = func() { stopped <- struct{}{} }
			if _, err := d.Deploy(t.Context(), spec, artifactResolved(), ""); err != nil {
				t.Fatal(err)
			}
			if name == "no answer" {
				<-stopped
				rt.lastRequest().OnExit(serving.StatusStopped, "")
			} else {
				for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
					rt.mu.Lock()
					n := len(rt.deployed)
					rt.mu.Unlock()
					if n > 0 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("not deployed")
					}
				}
				rt.lastRequest().OnExit(serving.StatusFailed, "cannot log in with hunter2-secret")
			}
			select {
			case reason := <-reasons:
				if !strings.Contains(reason, "cannot log in with [REDACTED]") {
					t.Fatalf("reason = %q", reason)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no report")
			}
		})
	}
}
