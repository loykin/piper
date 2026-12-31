package runrequest_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/notebook/execution"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/runrequest"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
	"github.com/loykin/piper/internal/template"
)

type fixture struct {
	*runrequest.Service
	policy  string
	mu      sync.Mutex
	started []runrequest.Start
	by      []string
	fail    error
	stop    context.CancelFunc
	repo    runrequest.Repository
}

func newFixture(t *testing.T, policy string) *fixture {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(); _ = repos.Close() })
	now := time.Now().UTC()
	if err := errors.Join(repos.Project.Create(ctx, "p"),
		repos.PipelineTemplate.Create(ctx, &template.Template{ID: "t1", ProjectID: "p", Name: "fit", Version: 3, YAML: "x", CreatedAt: now, UpdatedAt: now})); err != nil {
		t.Fatal(err)
	}
	f := &fixture{policy: policy, stop: stop, repo: repos.RunRequest}
	f.Service = runrequest.NewService(ctx, runrequest.Deps{
		Repo: repos.RunRequest, Templates: repos.PipelineTemplate,
		Policy: func(context.Context, string) (string, error) { return f.policy, nil },
		Check: func(_ context.Context, _ string, s runrequest.Start) error {
			if s.Runs[0].Params["bad"] != nil {
				return pipeline.InvalidRunInput(errors.New("bad parameter"))
			}
			return nil
		},
		Start: func(ctx context.Context, _ string, s runrequest.Start) ([]string, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.started = append(f.started, s)
			identity, _ := security.IdentityFromContext(ctx)
			f.by = append(f.by, identity.ID)
			if f.fail != nil {
				return nil, f.fail
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var ids []string
			for i := range s.Runs {
				ids = append(ids, fmt.Sprintf("%s-%d", s.OperationID, i))
			}
			return ids, nil
		},
	})
	return f
}

var (
	agent = runrequest.Actor{ID: "alice", ClientID: "claude", Role: security.ProjectRoleMember}
	admin = runrequest.Actor{ID: "root", Role: security.ProjectRoleAdmin}
)

func ask(n int) runrequest.Ask {
	a := runrequest.Ask{TemplateVersionID: "t1", Experiment: "exp"}
	for i := range n {
		a.Runs = append(a.Runs, template.SweepTrial{Params: map[string]any{"n": float64(i)}})
	}
	return a
}

func TestPolicyDecidesWhetherRunsStart(t *testing.T) {
	ctx := context.Background()

	f := newFixture(t, execution.PolicyDisabled)
	if _, err := f.Create(ctx, agent, "p", ask(1)); !errors.Is(err, runrequest.ErrDisabled) {
		t.Errorf("disabled = %v", err)
	}

	f = newFixture(t, execution.PolicyAllowed)
	r, err := f.Create(ctx, agent, "p", ask(2))
	if err != nil || r.Status != runrequest.StatusStarted || len(runrequest.NewResponse(r).RunIDs) != 2 {
		t.Errorf("allowed = %+v, %v", r, err)
	}

	f = newFixture(t, execution.PolicyApprovalRequired)
	r, err = f.Create(ctx, agent, "p", ask(2))
	if err != nil || r.Status != runrequest.StatusAwaitingApproval || len(f.started) != 0 {
		t.Fatalf("approval_required = %+v, %v, started %d", r, err, len(f.started))
	}
	// An admin's own request waits too, and two decisions at once start it once.
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Go(func() { _, errs[i] = f.Approve(ctx, admin, "p", r.ID) })
	}
	wg.Wait()
	refused := 0
	for _, err := range errs {
		if errors.Is(err, runrequest.ErrDecided) {
			refused++
		} else if err != nil {
			t.Error(err)
		}
	}
	got, _ := f.Get(ctx, "p", r.ID)
	if refused != 3 || len(f.started) != 1 || f.by[0] != "alice" || got.Status != runrequest.StatusStarted || got.DecidedBy != "root" || got.ClientID != "claude" {
		t.Errorf("refused %d, started %d by %v, got %+v", refused, len(f.started), f.by, got)
	}
}

func TestDenyAndCancelStartNothing(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, execution.PolicyApprovalRequired)
	first, _ := f.Create(ctx, agent, "p", ask(1))
	second, _ := f.Create(ctx, agent, "p", ask(1))
	if _, err := f.Cancel(ctx, runrequest.Actor{ID: "bob", Role: security.ProjectRoleMember}, "p", first.ID); !errors.Is(err, runrequest.ErrForbidden) {
		t.Errorf("another member's cancel = %v", err)
	}
	if r, err := f.Cancel(ctx, agent, "p", first.ID); err != nil || r.Status != runrequest.StatusCancelled {
		t.Errorf("cancel = %+v, %v", r, err)
	}
	if r, err := f.Deny(ctx, admin, "p", second.ID); err != nil || r.Status != runrequest.StatusDenied {
		t.Errorf("deny = %+v, %v", r, err)
	}
	for _, id := range []string{first.ID, second.ID} {
		if _, err := f.Approve(ctx, admin, "p", id); !errors.Is(err, runrequest.ErrDecided) {
			t.Errorf("approve after = %v", err)
		}
	}
	if _, err := f.Approve(ctx, admin, "other", first.ID); !errors.Is(err, runrequest.ErrNotFound) {
		t.Errorf("another project = %v", err)
	}
	if len(f.started) != 0 {
		t.Errorf("started %d", len(f.started))
	}
}

func TestRefusedRequestsAreNotStored(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, execution.PolicyApprovalRequired)
	bad := ask(1)
	bad.Runs[0].Params["bad"] = true
	unknown := ask(1)
	unknown.TemplateVersionID = "nope"
	unnamed := ask(2)
	unnamed.Experiment = " "
	for name, a := range map[string]runrequest.Ask{"bad": bad, "unknown": unknown, "unnamed": unnamed, "none": ask(0), "many": ask(101)} {
		if _, err := f.Create(ctx, agent, "p", a); !errors.Is(err, pipeline.ErrInvalidRunInput) {
			t.Errorf("%s = %v", name, err)
		}
	}
	if stored, err := f.List(ctx, "p", listing.Query{}); err != nil || stored.Total != 0 {
		t.Errorf("stored %d, %v", stored.Total, err)
	}
	for range 100 {
		if _, err := f.Create(ctx, agent, "p", ask(1)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.Create(ctx, agent, "p", ask(1)); !errors.Is(err, runrequest.ErrTooMany) {
		t.Errorf("101st waiting = %v", err)
	}
}

func TestAKeyAsksOnce(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, execution.PolicyAllowed)
	a := ask(1)
	a.IdempotencyKey = "k"
	var wg sync.WaitGroup
	ids := make([]string, 5)
	for i := range ids {
		wg.Go(func() {
			r, err := f.Create(ctx, agent, "p", a)
			if err != nil {
				t.Error(err)
				return
			}
			ids[i] = r.ID
		})
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] {
			t.Errorf("ids = %v", ids)
		}
	}
	if len(f.started) != 1 {
		t.Errorf("started %d times", len(f.started))
	}
	other := ask(2)
	other.IdempotencyKey = "k"
	if _, err := f.Create(ctx, agent, "p", other); !errors.Is(err, runrequest.ErrKeyReused) {
		t.Errorf("other content = %v", err)
	}
}

func TestAFailedStartSaysWhy(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		err  error
		want string
	}{
		{pipeline.InvalidRunInput(errors.New("template version t1 no longer exists")), "no longer exists"},
		{errors.New("dial db.internal"), "the server log says why"},
	} {
		f := newFixture(t, execution.PolicyAllowed)
		f.fail = tc.err
		r, err := f.Create(ctx, agent, "p", ask(1))
		if err != nil || r.Status != runrequest.StatusFailed || !strings.Contains(r.Error, tc.want) || strings.Contains(r.Error, "db.internal") {
			t.Errorf("%v = %+v, %v", tc.err, r, err)
		}
	}
}

// A server that stops while it starts the runs leaves the request to the next
// one, which starts it under the same operation. A caller that leaves does not.
func TestAnInterruptedStartIsContinued(t *testing.T) {
	left, leave := context.WithCancel(context.Background())
	f := newFixture(t, execution.PolicyApprovalRequired)
	r, _ := f.Create(left, agent, "p", ask(1))
	f.stop()
	if _, err := f.Approve(left, admin, "p", r.ID); err == nil {
		t.Fatal("approve on a stopping server succeeded")
	}
	if got, _ := f.repo.Get(context.Background(), "p", r.ID); got.Status != runrequest.StatusStarting {
		t.Fatalf("status = %s, want starting", got.Status)
	}
	leave()

	next := newFixture(t, execution.PolicyApprovalRequired)
	stored, _ := f.repo.Get(context.Background(), "p", r.ID)
	if err := next.repo.Create(context.Background(), stored); err != nil {
		t.Fatal(err)
	}
	if err := next.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := next.Get(context.Background(), "p", r.ID); got.Status != runrequest.StatusStarted || next.started[0].OperationID != r.ID {
		t.Errorf("recovered = %+v", got)
	}
}
