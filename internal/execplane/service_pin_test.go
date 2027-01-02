package execplane

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/artifact"
	"github.com/loykin/piper/internal/objectkey"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/serving"
)

// seedArtifactRun records a successful run of pipeline "train" with a
// fit/model artifact in the store.
func seedArtifactRun(t *testing.T, p *App, projectID, runID string, startedAt time.Time) {
	t.Helper()
	ctx := context.Background()
	if err := p.repos.Run.Create(ctx, &run.Run{ID: runID, ProjectID: projectID, PipelineName: "train", Status: run.StatusSuccess, StartedAt: startedAt, PipelineYAML: "x", ParamsJSON: "{}"}); err != nil {
		t.Fatal(err)
	}
	if err := p.store.Put(ctx, objectkey.Artifact(projectID, runID, "fit", "model")+"/w.bin", strings.NewReader("w"), 1); err != nil {
		t.Fatal(err)
	}
}

func restartRequest(projectID, name string) *http.Request {
	return httptest.NewRequest(http.MethodPost, "/api/projects/"+projectID+"/services/"+name+"/restart", nil)
}

func serviceRunID(t *testing.T, p *App, projectID, name string) string {
	t.Helper()
	svc, err := p.repos.Serving.Get(context.Background(), projectID, name)
	if err != nil || svc == nil {
		t.Fatalf("service %q: %+v, %v", name, svc, err)
	}
	return svc.RunID
}

// Restart serves the run the service was deployed from, even when the YAML
// says "latest" and a newer run succeeded; a redeploy re-resolves "latest"
// (overview A3).
func TestServiceRestartKeepsDeployedRun(t *testing.T) {
	p, driver, router := newServiceModelTestPiper(t)
	projectID := project.DefaultID
	t0 := time.Now().UTC().Add(-time.Hour)
	seedArtifactRun(t, p, projectID, "run-1", t0)

	yaml := serviceYAML("predictor", "    from_artifact: {pipeline: train, step: fit, artifact: model, run: latest}")
	if rec := serve(router, deployRequest(projectID, yaml)); rec.Code != http.StatusCreated {
		t.Fatalf("deploy = %d %s", rec.Code, rec.Body.String())
	}
	if got := serviceRunID(t, p, projectID, "predictor"); got != "run-1" {
		t.Fatalf("run_id after deploy = %q, want run-1", got)
	}

	seedArtifactRun(t, p, projectID, "run-2", t0.Add(time.Minute))

	if rec := serve(router, restartRequest(projectID, "predictor")); rec.Code != http.StatusNoContent {
		t.Fatalf("restart = %d %s", rec.Code, rec.Body.String())
	}
	if got := serviceRunID(t, p, projectID, "predictor"); got != "run-1" {
		t.Fatalf("run_id after restart = %q, want run-1", got)
	}
	if n, _ := driver.counts(); n != 2 || !strings.Contains(driver.deploys[1].Folder.HostDir, "run-1") {
		t.Fatalf("driver deploys=%d, restart spec=%+v, want run-1", n, driver.deploys[len(driver.deploys)-1])
	}

	// A redeploy of the same YAML re-resolves "latest".
	if rec := serve(router, replaceRequest(projectID, yaml)); rec.Code != http.StatusCreated {
		t.Fatalf("redeploy = %d %s", rec.Code, rec.Body.String())
	}
	if got := serviceRunID(t, p, projectID, "predictor"); got != "run-2" {
		t.Fatalf("run_id after redeploy = %q, want run-2", got)
	}
}

// readRuns calls read when a run is looked up, as the model of a service is read.
type readRuns struct {
	run.Repository
	read func()
}

func (r readRuns) Get(ctx context.Context, projectID, id string) (*run.Run, error) {
	r.read()
	return r.Repository.Get(ctx, projectID, id)
}

// A service deleted while a Restart reads its model stays deleted.
func TestServiceRestartDoesNotBringBackADeletedService(t *testing.T) {
	p, driver, router := newServiceModelTestPiper(t)
	projectID := project.DefaultID
	seedArtifactRun(t, p, projectID, "run-1", time.Now().UTC())
	yaml := serviceYAML("predictor", "    from_artifact: {pipeline: train, step: fit, artifact: model, run: latest}")
	if rec := serve(router, deployRequest(projectID, yaml)); rec.Code != http.StatusCreated {
		t.Fatalf("deploy = %d %s", rec.Code, rec.Body.String())
	}
	deleted := false
	p.resolver = artifact.NewResolver(readRuns{p.repos.Run, func() {
		if !deleted {
			deleted = true
			if err := p.DeleteService(context.Background(), projectID, "predictor"); err != nil {
				t.Error(err)
			}
		}
	}}, p.store)
	if err := p.RestartService(context.Background(), projectID, "predictor"); err == nil || !deleted {
		t.Errorf("restart = %v, deleted = %t", err, deleted)
	}
	if svc, err := p.repos.Serving.Get(context.Background(), projectID, "predictor"); svc != nil || err != nil {
		t.Errorf("the service is back: %+v, %v", svc, err)
	}
	if n, _ := driver.counts(); n != 1 {
		t.Errorf("started %d times, want 1", n)
	}
}

// A user deploys while on_success.deploy reads the model of the run that finished:
// the YAML that it read before does not come back over the user's.
func TestAutoDeployDoesNotUndoALaterDeploy(t *testing.T) {
	p, driver, router := newServiceModelTestPiper(t)
	ctx, projectID := context.Background(), project.DefaultID
	seedArtifactRun(t, p, projectID, "run-1", time.Now().UTC().Add(-time.Hour))
	seedArtifactRun(t, p, projectID, "run-2", time.Now().UTC())
	yaml := serviceYAML("predictor", "    from_artifact: {pipeline: train, step: fit, artifact: model, run: run-1}")
	if rec := serve(router, deployRequest(projectID, yaml)); rec.Code != http.StatusCreated {
		t.Fatalf("deploy = %d %s", rec.Code, rec.Body.String())
	}
	edited, read := yaml+"# edited\n", false
	p.resolver = artifact.NewResolver(readRuns{p.repos.Run, func() {
		if !read {
			read = true
			if _, err := p.DeployService(ctx, projectID, []byte(edited)); err != nil {
				t.Error(err)
			}
		}
	}}, p.store)
	if err := p.deployRun(ctx, projectID, "predictor", "run-2"); !errors.Is(err, serving.ErrNotNewest) || !read {
		t.Errorf("auto deploy = %v, read = %t", err, read)
	}
	svc, err := p.repos.Serving.Get(ctx, projectID, "predictor")
	if err != nil || svc.YAML != edited || svc.RunID != "run-1" {
		t.Errorf("service = %+v, %v; want the user's", svc, err)
	}
	if n, _ := driver.counts(); n != 2 {
		t.Errorf("started %d times, want 2", n)
	}
	if err := p.deployRun(ctx, projectID, "predictor", "run-2"); err != nil {
		t.Fatal(err)
	}
	if svc, err := serving.Newest(ctx, p.repos.Serving, projectID, "predictor"); err != nil || svc.YAML != edited || svc.RunID != "run-2" {
		t.Errorf("service = %+v, %v; want the user's YAML with the new run", svc, err)
	}
}

// When the pinned run's artifact is gone, Restart answers 400 not found and
// does not fall back to "latest".
func TestServiceRestartPinnedRunGoneIsNotFound(t *testing.T) {
	p, driver, router := newServiceModelTestPiper(t)
	projectID := project.DefaultID
	t0 := time.Now().UTC().Add(-time.Hour)
	seedArtifactRun(t, p, projectID, "run-1", t0)
	yaml := serviceYAML("predictor", "    from_artifact: {pipeline: train, step: fit, artifact: model, run: latest}")
	if rec := serve(router, deployRequest(projectID, yaml)); rec.Code != http.StatusCreated {
		t.Fatalf("deploy = %d %s", rec.Code, rec.Body.String())
	}
	seedArtifactRun(t, p, projectID, "run-2", t0.Add(time.Minute))
	if err := p.store.Delete(context.Background(), objectkey.Artifact(projectID, "run-1", "fit", "model")+"/w.bin"); err != nil {
		t.Fatal(err)
	}

	rec := serve(router, restartRequest(projectID, "predictor"))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "artifact train/fit/model of run run-1 not found") {
		t.Fatalf("restart = %d %s, want 400 model of run run-1 not found", rec.Code, rec.Body.String())
	}
	if deploys, stops := driver.counts(); deploys != 1 || stops != 0 {
		t.Fatalf("driver deploys=%d stops=%d, want the running version untouched", deploys, stops)
	}
}

// on_success.deploy pins the finished run and stores the service's YAML
// byte-identical; a later Restart keeps that run.
func TestOnSuccessDeployPinsFinishedRunAndKeepsYAML(t *testing.T) {
	p, _, router := newServiceModelTestPiper(t)
	projectID := project.DefaultID
	t0 := time.Now().UTC().Add(-time.Hour)
	seedArtifactRun(t, p, projectID, "run-1", t0)

	// Comments, key order and quoting that a yaml.Marshal round trip would
	// rewrite.
	yaml := "# the predictor\n" + serviceYAML("predictor", "    from_artifact: {pipeline: \"train\", step: fit, artifact: model, run: latest}  # pinned at deploy")
	if rec := serve(router, deployRequest(projectID, yaml)); rec.Code != http.StatusCreated {
		t.Fatalf("deploy = %d %s", rec.Code, rec.Body.String())
	}

	seedArtifactRun(t, p, projectID, "run-2", t0.Add(time.Minute))
	// A newer run that is not the one finishing: the deploy must pin run-2,
	// not resolve "latest".
	seedArtifactRun(t, p, projectID, "run-3", t0.Add(2*time.Minute))

	pl := &pipeline.Pipeline{Spec: pipeline.PipelineSpec{OnSuccess: &pipeline.OnOutcome{Deploy: &pipeline.DeployTrigger{Service: "predictor"}}}}
	ctx := project.WithContext(context.Background(), project.Context{ID: projectID})
	p.runs.HandleRunSuccess(ctx, "run-2", pl)

	svc, err := p.repos.Serving.Get(context.Background(), projectID, "predictor")
	if err != nil || svc == nil {
		t.Fatalf("service: %+v, %v", svc, err)
	}
	if svc.RunID != "run-2" {
		t.Fatalf("run_id after on_success.deploy = %q, want run-2", svc.RunID)
	}
	if svc.YAML != yaml {
		t.Fatalf("stored YAML changed:\n%s\nwant:\n%s", svc.YAML, yaml)
	}

	if rec := serve(router, restartRequest(projectID, "predictor")); rec.Code != http.StatusNoContent {
		t.Fatalf("restart = %d %s", rec.Code, rec.Body.String())
	}
	if got := serviceRunID(t, p, projectID, "predictor"); got != "run-2" {
		t.Fatalf("run_id after restart = %q, want run-2", got)
	}
}
