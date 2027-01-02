package serving_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/serving"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/workloadlog"
)

const projectID, name = "project-a", "demo"

// runtime is a driver whose servers are the ids in runs.
type runtime struct {
	report folderserver.Report
	// rollout leaves what a deployment replaces running; the test ends it.
	rollout                         bool
	validateErr, deployErr, stopErr error
	// during is called in Deploy, when what it replaces has ended.
	during func(folderserver.Spec)

	mu       sync.Mutex
	runs     []string
	deployed []folderserver.Spec
	stops    int
}

func (r *runtime) ValidateSpec(folderserver.Spec) error { return r.validateErr }

func (r *runtime) Deploy(_ context.Context, spec folderserver.Spec, replaces []folderserver.Server) (folderserver.Placement, error) {
	if !r.rollout {
		if err := r.end(replaces, history.ReasonReplaced); err != nil {
			return folderserver.Placement{}, err
		}
	}
	if r.during != nil {
		r.during(spec)
	}
	if r.deployErr != nil {
		return folderserver.Placement{}, r.deployErr
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runs, r.deployed = append(r.runs, spec.Deployment), append(r.deployed, spec)
	return folderserver.Placement{Endpoint: "http://" + spec.Deployment}, nil
}

func (r *runtime) Stop(_ context.Context, deployments []folderserver.Server) error {
	return r.end(deployments, "")
}

func (r *runtime) end(deployments []folderserver.Server, reason string) error {
	r.stops += len(deployments)
	if r.stopErr != nil {
		return r.stopErr
	}
	for _, s := range deployments {
		r.mu.Lock()
		r.runs = slices.DeleteFunc(r.runs, func(id string) bool { return id == s.Deployment })
		r.mu.Unlock()
		if err := r.report(s, serving.StatusStopped, reason); err != nil {
			return err
		}
	}
	return nil
}

func (*runtime) Logs(context.Context, folderserver.Server, string, bool, func(workloadlog.Line) error) error {
	return nil
}
func (*runtime) RemoveLog(context.Context, folderserver.Server) error { return nil }

// bench is the real Manager and repository on a runtime that does as it is told.
type bench struct {
	*testing.T
	*serving.Manager
	repos *execstore.Repos
	rt    *runtime
	said  []string // the statuses that were published
}

func newBench(t *testing.T) *bench {
	t.Helper()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	if err := repos.Project.Create(t.Context(), projectID); err != nil {
		t.Fatal(err)
	}
	sink := serving.NewStatusSink(repos.Serving)
	b := &bench{T: t, repos: repos, rt: &runtime{report: func(s folderserver.Server, status, reason string) error {
		return sink.Update(context.Background(), s.ProjectID, s.Name, s.Deployment, status, reason)
	}}}
	b.Manager = serving.NewWithStatusSink(repos.Serving, b.rt, sink)
	b.SetEventPublisher(published(func(e event.Event) {
		if e.Type == "service.status" {
			b.said = append(b.said, fmt.Sprint(e.Fields["status"]))
		}
	}))
	return b
}

type published func(event.Event)

func (f published) Publish(e event.Event) { f(e) }

func spec() serving.ModelService {
	svc := serving.ModelService{}
	svc.Metadata.Name = name
	svc.Spec.Model.FromUpload = "model"
	svc.Spec.Run = serving.ModelServiceRun{Command: []string{"serve"}, Port: 8080}
	return svc
}

// deploy deploys yaml with its own text as the run.
func (b *bench) deploy(yaml string, from *serving.Service) (*serving.Service, error) {
	if r, err := b.repos.Run.Get(context.Background(), projectID, yaml); err == nil && r == nil {
		if err := b.repos.Run.Create(context.Background(), &run.Run{ProjectID: projectID, ID: yaml, Status: run.StatusSuccess, StartedAt: time.Now()}); err != nil {
			b.Error(err)
		}
	}
	return b.Deploy(context.Background(), projectID, spec(), serving.ResolvedModel{RunID: yaml}, yaml, from)
}

func (b *bench) must(yaml string) *serving.Service {
	b.Helper()
	svc, err := b.deploy(yaml, nil)
	if err != nil {
		b.Fatal(err)
	}
	return svc
}

// tell reports a state as the runtime does.
func (b *bench) tell(svc *serving.Service, status, reason string) {
	b.Helper()
	if err := b.rt.report(folderserver.Server{ProjectID: projectID, Name: name, Deployment: svc.ID}, status, reason); err != nil {
		b.Fatal(err)
	}
}

// want compares what the service is, its deployments, newest first, and its
// history, oldest first, each as "<yaml> <status> <reason>".
func (b *bench) want(service string, deployments, history []string) {
	b.Helper()
	ctx := context.Background()
	show := func(yaml, status, reason string) string {
		return strings.TrimSpace(yaml + " " + status + " " + reason)
	}
	svc, err := b.repos.Serving.Get(ctx, projectID, name)
	if err != nil {
		b.Fatal(err)
	}
	got := ""
	if svc != nil {
		got = show(svc.YAML, svc.Status, svc.Reason)
	}
	rows, err := b.repos.Serving.Deployments(ctx, projectID, name)
	if err != nil {
		b.Fatal(err)
	}
	var live []string
	for _, r := range rows {
		live = append(live, show(r.YAML, r.Status, r.Reason))
	}
	page, err := b.repos.Serving.ListHistory(ctx, projectID, listing.Query{})
	if err != nil {
		b.Fatal(err)
	}
	var ended []string
	for _, r := range page.Items {
		ended = append(ended, show(r.YAML, r.Status, r.Reason))
	}
	slices.Reverse(ended)
	if got != service || !slices.Equal(live, deployments) || !slices.Equal(ended, history) {
		b.Fatalf("service = %q, deployments = %q, history = %q\nwant      %q               %q            %q", got, live, ended, service, deployments, history)
	}
}

// Two deploys at once mixed: the row said that the one answers, and the other did.
func TestDeploysAtOnceTakeTurns(t *testing.T) {
	b := newBench(t)
	b.tell(b.must("old"), serving.StatusRunning, "")
	done := make(chan error, 1)
	b.rt.during = func(folderserver.Spec) {
		b.rt.during = nil
		go func() {
			_, err := b.deploy("A", nil)
			done <- err
		}()
		time.Sleep(100 * time.Millisecond) // A could run as a whole
	}
	first := b.must("B")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(b.rt.runs) != 1 || b.rt.runs[0] == first.ID {
		t.Fatalf("runs = %v, want the later one alone", b.rt.runs)
	}
	b.want("A starting", []string{"A starting"}, []string{"old stopped replaced", "B stopped replaced"})
}

// One service does not wait for another, nor a command for one that is over.
func TestTurnsAreOfOneService(t *testing.T) {
	b := newBench(t)
	b.rt.during = func(folderserver.Spec) {
		b.rt.during = nil
		other := spec()
		other.Metadata.Name = "other"
		if _, err := b.Deploy(context.Background(), projectID, other, serving.ResolvedModel{}, "other", nil); err != nil {
			t.Error(err)
		}
	}
	b.must("A")
	if err := b.Delete(t.Context(), projectID, "other"); err != nil {
		t.Fatal(err)
	}
}

// A command that started from a deployment does not put it over a later one.
func TestACommandFromAnOldDeploymentIsRefused(t *testing.T) {
	b := newBench(t)
	old := b.must("old")
	again, err := b.deploy("old", old)
	if err != nil {
		t.Fatal(err)
	}
	refused := func(from *serving.Service) {
		t.Helper()
		if _, err := b.deploy("stale", from); !errors.Is(err, serving.ErrNotNewest) {
			t.Fatalf("deploy from %s = %v", from.ID, err)
		}
	}
	refused(old)
	if err := b.Delete(t.Context(), projectID, name); err != nil {
		t.Fatal(err)
	}
	refused(again)
	b.must("new")
	refused(again)
	b.want("new starting", []string{"new starting"}, []string{"old stopped replaced", "old stopped"})
	if err := b.rt.report(folderserver.Server{ProjectID: projectID, Name: name, Deployment: again.ID}, serving.StatusRunning, ""); !errors.Is(err, folderserver.ErrNotFound) {
		t.Fatalf("a report about a deployment that is gone: %v", err)
	}
}

// A driver may let the old one answer until the new one does.
func TestRollout(t *testing.T) {
	b := newBench(t)
	b.rt.rollout = true
	one := b.must("one")
	b.tell(one, serving.StatusRunning, "")
	two := b.must("two")
	b.want("one running", []string{"two starting", "one running"}, nil)
	b.tell(two, serving.StatusFailed, "no model")
	b.want("one running", []string{"two failed no model", "one running"}, nil)

	// A repaired version meets that rollout: each that may answer keeps its row.
	three := b.must("three")
	if svc, err := b.repos.Serving.Get(t.Context(), projectID, name); err != nil || svc.ID != one.ID || svc.Endpoint != "http://"+one.ID {
		t.Fatalf("service = %+v, %v; want the one that answers", svc, err)
	}
	b.tell(two, serving.StatusRunning, "")
	b.tell(one, serving.StatusStopped, history.ReasonReplaced)
	b.want("two running", []string{"three starting", "two running"}, []string{"one stopped replaced"})
	b.tell(three, serving.StatusRunning, "")
	b.want("three running", []string{"three running", "two running"}, []string{"one stopped replaced"})
	b.tell(two, serving.StatusStopped, history.ReasonReplaced)
	b.want("three running", []string{"three running"}, []string{"one stopped replaced", "two stopped replaced"})

	// Delete ends all of them, the newest first.
	b.must("four")
	if err := b.Delete(t.Context(), projectID, name); err != nil {
		t.Fatal(err)
	}
	if b.rt.stops != 2 {
		t.Fatalf("stopped %d deployments, want 2", b.rt.stops)
	}
	b.want("", nil, []string{"one stopped replaced", "two stopped replaced", "four stopped", "three stopped"})
}

// The old version dies while the new one starts: nothing answers.
func TestTheOldOneDiesDuringARollout(t *testing.T) {
	b := newBench(t)
	b.rt.rollout = true
	one := b.must("one")
	b.tell(one, serving.StatusRunning, "")
	b.must("two")
	b.tell(one, serving.StatusFailed, "exit 1")
	b.want("two starting", []string{"two starting", "one failed exit 1"}, nil)
	b.tell(one, serving.StatusStopped, history.ReasonReplaced)
	b.want("two starting", []string{"two starting"}, []string{"one failed exit 1"})
}

// The runtime cannot end the old one: the new one failed, and the old one runs on.
func TestTheOldOneCannotBeStopped(t *testing.T) {
	b := newBench(t)
	b.tell(b.must("old"), serving.StatusRunning, "")
	b.rt.stopErr = errors.New("runtime unavailable")
	if _, err := b.deploy("new", nil); !errors.Is(err, b.rt.stopErr) {
		t.Fatalf("deploy = %v", err)
	}
	b.want("old running", []string{"new failed runtime unavailable", "old running"}, nil)
	for what, command := range map[string]func(context.Context, string, string) error{"stop": b.Stop, "delete": b.Delete} {
		if err := command(t.Context(), projectID, name); !errors.Is(err, b.rt.stopErr) {
			t.Fatalf("%s = %v", what, err)
		}
	}
	b.want("old running", []string{"new failed runtime unavailable", "old running"}, nil)
	b.rt.stopErr = nil
	if err := b.Stop(t.Context(), projectID, name); err != nil {
		t.Fatal(err)
	}
	b.want("new failed runtime unavailable", []string{"new failed runtime unavailable"}, []string{"old stopped"})
}

// Piper ended between the row and the runtime: the next command replaces it.
func TestADeploymentThatNeverStartedIsReplaced(t *testing.T) {
	b := newBench(t)
	if _, err := b.repos.Serving.Add(t.Context(), &serving.Service{ProjectID: projectID, Name: name, ID: "lost", YAML: "lost", Status: serving.StatusStarting}); err != nil {
		t.Fatal(err)
	}
	b.must("new")
	b.want("new starting", []string{"new starting"}, []string{"lost stopped replaced"})
}

// A redeploy records the deployment it replaces as it ended: a live one stopped
// and replaced, now; one that had ended keeps its status, reason and end.
func TestReplacedDeploymentsGoToTheHistory(t *testing.T) {
	for end, want := range map[[2]string]string{
		{}:                                 "old stopped replaced",
		{serving.StatusRunning, ""}:        "old stopped replaced",
		{serving.StatusFailed, "exit 1"}:   "old failed exit 1",
		{serving.StatusStopped, ""}:        "old stopped",
		{serving.StatusStopped, "in time"}: "old stopped in time",
	} {
		b := newBench(t)
		old := b.must("old")
		if end[0] != "" {
			b.tell(old, end[0], end[1])
		}
		old, err := b.repos.Serving.Get(t.Context(), projectID, name)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
		b.must("new")
		b.want("new starting", []string{"new starting"}, []string{want})
		page, err := b.repos.Serving.ListHistory(t.Context(), projectID, listing.Query{})
		if err != nil {
			t.Fatal(err)
		}
		ended := page.Items[0]
		kept := end[0] == serving.StatusFailed || end[0] == serving.StatusStopped
		if ended.EndedAt.Equal(old.UpdatedAt) != kept || !ended.StartedAt.Equal(old.CreatedAt) || ended.RunID != "old" {
			t.Errorf("%v: history = %+v of %+v", end, ended, old)
		}
	}
}

// What the runtime refuses is refused before anything of the service is touched.
func TestARejectedSpecChangesNothing(t *testing.T) {
	b := newBench(t)
	b.rt.validateErr = errors.New("driver.docker.image is required")
	if _, err := b.deploy("new", nil); !errors.Is(err, b.rt.validateErr) {
		t.Fatalf("deploy = %v", err)
	}
	b.want("", nil, nil)
	b.rt.validateErr = nil
	b.tell(b.must("old"), serving.StatusRunning, "")
	b.rt.validateErr = errors.New("driver.docker.image is required")
	if _, err := b.deploy("new", nil); !errors.Is(err, b.rt.validateErr) {
		t.Fatalf("deploy = %v", err)
	}
	b.want("old running", []string{"old running"}, nil)
	if b.rt.stops != 0 {
		t.Fatal("the running one was stopped")
	}
}

func TestDeployRecordsWhatItDeploys(t *testing.T) {
	b := newBench(t)
	ctx := security.WithIdentity(t.Context(), &security.Identity{ID: "dana"})
	b.rt.during = func(s folderserver.Spec) { // the runtime can report before Deploy returns
		b.tell(&serving.Service{ID: s.Deployment}, serving.StatusRunning, "")
	}
	svc, err := b.Deploy(ctx, projectID, spec(), serving.ResolvedModel{}, "yaml", nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := b.rt.deployed[0]; s.ProjectID != projectID || s.Name != name || s.Deployment != svc.ID || svc.ID == "" {
		t.Errorf("spec = %+v", s)
	}
	if svc.Status != serving.StatusRunning || svc.Endpoint != "http://"+svc.ID || svc.YAML != "yaml" || svc.CreatedBy != "dana" || svc.Artifact != "upload:model" {
		t.Errorf("service = %+v", svc)
	}
}

// A failure to start is an event like one the runtime reports later, so an alert
// on failed services sees both.
func TestAFailedDeploy(t *testing.T) {
	b := newBench(t)
	b.rt.deployErr = errors.New("runtime unavailable")
	if _, err := b.deploy("new", nil); !errors.Is(err, b.rt.deployErr) {
		t.Fatalf("deploy = %v", err)
	}
	b.want("new failed runtime unavailable", []string{"new failed runtime unavailable"}, nil)
	if !slices.Equal(b.said, []string{serving.StatusFailed}) {
		t.Fatalf("published %q", b.said)
	}
}

// Drivers report on every look, so a repeated report writes and says nothing, and the
// stop of a failed service does not hide that it failed.
func TestOnlyChangesAreStored(t *testing.T) {
	b := newBench(t)
	svc := b.must("one")
	for _, r := range [][2]string{
		{serving.StatusRunning, ""}, {serving.StatusRunning, ""},
		{serving.StatusFailed, "exit 1"}, {serving.StatusFailed, "exit 1; restarted twice"}, {serving.StatusStopped, ""},
	} {
		b.tell(svc, r[0], r[1])
	}
	if !slices.Equal(b.said, []string{serving.StatusRunning, serving.StatusFailed}) {
		t.Fatalf("published %q", b.said)
	}
	b.want("one failed exit 1", []string{"one failed exit 1"}, nil)
	if err := b.Stop(t.Context(), projectID, name); err != nil {
		t.Fatal(err)
	}
	b.want("one failed exit 1", []string{"one failed exit 1"}, nil)
	if b.rt.stops != 1 {
		t.Fatal("the runtime was not asked to clean up after it")
	}
	b.tell(svc, serving.StatusRunning, "") // Kubernetes started it again
	b.want("one running", []string{"one running"}, nil)
}

func TestDelete(t *testing.T) {
	b := newBench(t)
	if err := b.Delete(t.Context(), projectID, name); !errors.Is(err, folderserver.ErrNotFound) {
		t.Fatalf("delete of no service = %v", err)
	}
	b.tell(b.must("one"), serving.StatusRunning, "")
	if err := b.Stop(t.Context(), projectID, name); err != nil {
		t.Fatal(err)
	}
	if err := b.Delete(t.Context(), projectID, name); err != nil {
		t.Fatal(err)
	}
	if b.rt.stops != 1 {
		t.Fatalf("stopped %d times, want once", b.rt.stops)
	}
	b.want("", nil, []string{"one stopped"})
}
