package execplane

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/loykin/piper/internal/artifact"
	"github.com/loykin/piper/internal/folderserver"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
	"github.com/loykin/piper/internal/serving"
)

// DeployService parses a ModelService YAML and deploys it. A from_artifact
// model resolves the YAML's run ("latest" or an id) now.
func (p *App) DeployService(ctx context.Context, projectID string, yamlBytes []byte) (*serving.Service, error) {
	if projectID == "" {
		return nil, fmt.Errorf("project ID is required")
	}
	return p.deployService(ctx, projectID, yamlBytes, "", nil)
}

// redeploy deploys from again with the model of runID, which replaces the run the
// YAML names (overview A3); empty is an upload. Manager refuses it when from is no
// longer the newest, as reading the model can take minutes.
func (p *App) redeploy(ctx context.Context, from *serving.Service, runID string) error {
	if from.YAML == "" {
		return fmt.Errorf("service %q has no stored YAML; cannot deploy it again", from.Name)
	}
	_, err := p.deployService(ctx, from.ProjectID, []byte(from.YAML), runID, from)
	return err
}

// deployService stores the YAML as given; the resolved run is recorded in the
// deployment's run_id. Manager owns failure marking: it records a runtime start error
// on the row it wrote, and a rejected spec writes nothing.
func (p *App) deployService(ctx context.Context, projectID string, yamlBytes []byte, pinnedRunID string, from *serving.Service) (*serving.Service, error) {
	ctx = project.WithContext(ctx, project.Context{ID: projectID})
	svc, model, err := p.prepareService(ctx, projectID, yamlBytes, pinnedRunID)
	if err != nil {
		return nil, err
	}
	rec, err := p.serving.manager.Deploy(ctx, projectID, *svc, model, string(yamlBytes), from)
	if err != nil {
		return nil, fmt.Errorf("deploy service: %w", err)
	}
	return rec, nil
}

// prepareService reads what yamlBytes deploys. It can take minutes: on bare
// metal it downloads the model.
func (p *App) prepareService(ctx context.Context, projectID string, yamlBytes []byte, pinnedRunID string) (svc *serving.ModelService, model serving.ResolvedModel, err error) {
	svc, err = serving.Parse(yamlBytes)
	if err != nil {
		return nil, model, err
	}
	// Validate, then resolve, then deploy: a spec the manager would reject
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

// RestartService deploys the newest version again with the run it has, not the
// YAML's "latest": a Restart serves the same model. If that run or its artifact is
// gone the resolver answers artifact.ErrNotFound.
func (p *App) RestartService(ctx context.Context, projectID, name string) error {
	newest, err := p.newestService(ctx, projectID, name)
	if err != nil {
		return err
	}
	return p.redeploy(ctx, newest, newest.RunID)
}

// deployRun deploys the newest version with the run that has finished
// (on_success.deploy).
func (p *App) deployRun(ctx context.Context, projectID, name, runID string) error {
	newest, err := p.newestService(ctx, projectID, name)
	if err != nil {
		return err
	}
	return p.redeploy(ctx, newest, runID)
}

func (p *App) newestService(ctx context.Context, projectID, name string) (*serving.Service, error) {
	newest, err := serving.Newest(ctx, p.repos.Serving, projectID, name)
	if err == nil && newest == nil {
		err = fmt.Errorf("%w: service %q", folderserver.ErrNotFound, name)
	}
	return newest, err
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
		for _, svc := range services.Items {
			if !svc.IsLost() {
				continue
			}
			// It stays the deployment of who deployed it.
			err = p.redeploy(security.WithIdentity(ctx, &security.Identity{ID: svc.CreatedBy}), svc, svc.RunID)
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				slog.Info("service started again", "project_id", pr.ID, "name", svc.Name)
				continue
			}
			slog.Warn("service could not be started again", "project_id", pr.ID, "name", svc.Name, "err", err)
			// Not there: it was deleted or deployed meanwhile, or its start failed and says why.
			err = p.serving.manager.Fail(ctx, svc, "could not be started again after Piper restarted: "+err.Error())
			if err != nil && !errors.Is(err, folderserver.ErrNotFound) {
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
