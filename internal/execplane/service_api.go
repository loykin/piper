package execplane

import (
	"context"
	"fmt"

	"github.com/loykin/piper/internal/artifact"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/serving"
)

// DeployService parses a ModelService YAML and deploys it. A from_artifact
// model resolves the YAML's run ("latest" or an id) now.
func (p *App) DeployService(ctx context.Context, projectID string, yamlBytes []byte) (*serving.Service, error) {
	return p.deployService(ctx, projectID, yamlBytes, "")
}

// deployService deploys yamlBytes in projectID. pinnedRunID, when set,
// replaces the from_artifact run the YAML names (overview A3): Restart
// passes the run the service was deployed from and on_success.deploy the
// run that just finished. Empty resolves the YAML's run. The YAML is stored
// as given either way; the resolved run is recorded in services.run_id.
func (p *App) deployService(ctx context.Context, projectID string, yamlBytes []byte, pinnedRunID string) (*serving.Service, error) {
	if projectID == "" {
		return nil, fmt.Errorf("project ID is required")
	}
	ctx = project.WithContext(ctx, project.Context{ID: projectID})
	svc, err := serving.Parse(yamlBytes)
	if err != nil {
		return nil, err
	}
	// Validate, then resolve, then replace: a spec the manager would reject
	// or a model that does not exist (artifact.ErrNotFound) answers
	// before the running version is stopped.
	if err := p.serving.manager.Validate(*svc); err != nil {
		return nil, err
	}
	ref := svc.Spec.Model
	if pinnedRunID != "" {
		if ref.FromArtifact == nil {
			return nil, fmt.Errorf("service %q serves upload %q; it cannot be pinned to run %s", svc.Metadata.Name, ref.FromUpload, pinnedRunID)
		}
		pinned := *ref.FromArtifact
		pinned.Run = pinnedRunID
		ref.FromArtifact = &pinned
	}
	model, err := p.resolveServiceModel(ctx, projectID, ref)
	if err != nil {
		return nil, err
	}

	// Manager owns failure marking: it records a runtime start error on the
	// row it wrote, and a rejected spec writes nothing (and leaves any
	// running version alone).
	rec, err := p.serving.manager.Replace(ctx, projectID, *svc, model, string(yamlBytes))
	if err != nil {
		return nil, fmt.Errorf("deploy service: %w", err)
	}
	return rec, nil
}

// resolveServiceModel resolves ref in projectID (which folder) and plans
// how this runtime's workload gets that folder (composeAccess).
func (p *App) resolveServiceModel(ctx context.Context, projectID string, ref serving.ModelRef) (serving.ResolvedModel, error) {
	var stored artifact.Folder
	var err error
	if ref.FromArtifact != nil {
		stored, err = p.resolver.Artifact(ctx, projectID, *ref.FromArtifact)
	} else {
		stored, err = p.resolver.Upload(ctx, projectID, ref.FromUpload)
	}
	if err != nil {
		return serving.ResolvedModel{}, err
	}
	folder, err := p.access.planFolder(ctx, projectID, stored.Key)
	if err != nil {
		return serving.ResolvedModel{}, err
	}
	return serving.ResolvedModel{RunID: stored.RunID, Folder: folder}, nil
}

func (p *App) StopService(ctx context.Context, projectID, name string) error {
	return p.serving.manager.Stop(ctx, projectID, name)
}

func (p *App) DeleteService(ctx context.Context, projectID, name string) error {
	return p.serving.manager.Delete(ctx, projectID, name)
}

func (p *App) RestartService(ctx context.Context, projectID, name string) error {
	rec, err := p.repos.Serving.Get(ctx, projectID, name)
	if err != nil || rec == nil {
		return fmt.Errorf("service %q not found", name)
	}
	if rec.YAML == "" {
		return fmt.Errorf("service %q has no stored YAML; cannot restart", name)
	}
	// The run the service was deployed from, not the YAML's "latest": a
	// Restart serves the same model. If that run or its artifact is gone the
	// resolver answers artifact.ErrNotFound.
	_, err = p.deployService(ctx, projectID, []byte(rec.YAML), rec.RunID)
	return err
}

func (p *App) ListServices(ctx context.Context) ([]*serving.Service, error) {
	projectContext, _ := project.FromContext(ctx)
	return p.repos.Serving.List(ctx, projectContext.ID, 0, 0)
}

func (p *App) GetService(ctx context.Context, name string) (*serving.Service, error) {
	projectContext, _ := project.FromContext(ctx)
	return p.repos.Serving.Get(ctx, projectContext.ID, name)
}
