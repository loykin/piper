package execplane

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/loykin/piper/internal/artifact"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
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
	svc, model, err := p.prepareService(ctx, projectID, yamlBytes, pinnedRunID)
	if err != nil {
		return nil, err
	}
	return p.replaceService(ctx, projectID, svc, model, yamlBytes)
}

// prepareService reads what yamlBytes deploys. It can take minutes: on bare
// metal it downloads the model.
func (p *App) prepareService(ctx context.Context, projectID string, yamlBytes []byte, pinnedRunID string) (svc *serving.ModelService, model serving.ResolvedModel, err error) {
	svc, err = serving.Parse(yamlBytes)
	if err != nil {
		return nil, model, err
	}
	// Validate, then resolve, then replace: a spec the manager would reject
	// or a model that does not exist (artifact.ErrNotFound) answers
	// before the running version is stopped.
	if err := p.serving.manager.Validate(*svc); err != nil {
		return nil, model, err
	}
	ref := svc.Spec.Model
	if pinnedRunID != "" {
		if ref.FromArtifact == nil {
			return nil, model, fmt.Errorf("service %q serves upload %q; it cannot be pinned to run %s", svc.Metadata.Name, ref.FromUpload, pinnedRunID)
		}
		pinned := *ref.FromArtifact
		pinned.Run = pinnedRunID
		ref.FromArtifact = &pinned
	}
	model, err = p.resolveServiceModel(ctx, projectID, ref)
	return svc, model, err
}

func (p *App) replaceService(ctx context.Context, projectID string, svc *serving.ModelService, model serving.ResolvedModel, yamlBytes []byte) (*serving.Service, error) {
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
	ctx = project.WithContext(ctx, project.Context{ID: projectID})
	svc, model, err := p.prepareService(ctx, projectID, []byte(rec.YAML), rec.RunID)
	if err != nil {
		return err
	}
	// Somebody can have deleted or deployed it while its model was read.
	now, err := p.repos.Serving.Get(ctx, projectID, name)
	if err != nil {
		return err
	}
	if now == nil || now.YAML != rec.YAML || now.RunID != rec.RunID {
		return fmt.Errorf("service %q was deleted or deployed again meanwhile", name)
	}
	_, err = p.replaceService(ctx, projectID, svc, model, []byte(rec.YAML))
	return err
}

// restartLostServices starts the services again that ended while Piper was not
// running, on bare metal with the host or the container Piper is in. Nobody
// stopped them, and on docker and k8s they would still run. One that cannot
// start is failed, so that it is tried once and says why. A server that stops
// meanwhile leaves the rest to its next start.
func (p *App) restartLostServices(ctx context.Context) {
	projects, err := p.repos.Project.List(ctx)
	if err != nil {
		slog.Warn("cannot look for services to start again", "err", err)
		return
	}
	for _, pr := range projects {
		services, err := p.repos.Serving.List(ctx, pr.ID, listing.Query{})
		if err != nil {
			slog.Warn("cannot look for services to start again", "project_id", pr.ID, "err", err)
			continue
		}
		for _, listed := range services.Items {
			if !listed.IsLost() {
				continue
			}
			// Somebody can have restarted or deleted it since it was listed.
			svc, err := p.repos.Serving.Get(ctx, pr.ID, listed.Name)
			if err != nil || svc == nil || !svc.IsLost() {
				continue
			}
			// It stays the deployment of who deployed it.
			err = p.RestartService(security.WithIdentity(ctx, &security.Identity{ID: svc.CreatedBy}), pr.ID, svc.Name)
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				slog.Info("service started again", "project_id", pr.ID, "name", svc.Name)
				continue
			}
			slog.Warn("service could not be started again", "project_id", pr.ID, "name", svc.Name, "err", err)
			if now, getErr := p.repos.Serving.Get(ctx, pr.ID, svc.Name); getErr != nil || now == nil || !now.IsLost() {
				continue // deleted or deployed meanwhile, or its start failed and says why
			}
			if err := p.serving.manager.Fail(ctx, pr.ID, svc.Name, "could not be started again after Piper restarted: "+err.Error()); err != nil {
				slog.Warn("record service failure", "project_id", pr.ID, "name", svc.Name, "err", err)
			}
		}
	}
}

func (p *App) ListServices(ctx context.Context) ([]*serving.Service, error) {
	projectContext, _ := project.FromContext(ctx)
	page, err := p.repos.Serving.List(ctx, projectContext.ID, listing.Query{})
	return page.Items, err
}

func (p *App) GetService(ctx context.Context, name string) (*serving.Service, error) {
	projectContext, _ := project.FromContext(ctx)
	return p.repos.Serving.Get(ctx, projectContext.ID, name)
}
