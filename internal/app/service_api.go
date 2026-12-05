package app

import (
	"context"
	"fmt"

	"github.com/loykin/piper/pkg/project"
	"github.com/loykin/piper/pkg/serving"
)

// DeployService parses a ModelService YAML and deploys it.
func (p *App) DeployService(ctx context.Context, projectID string, yamlBytes []byte) (*serving.Service, error) {
	if projectID == "" {
		return nil, fmt.Errorf("project ID is required")
	}
	ctx = project.WithContext(ctx, project.Context{ID: projectID})
	return p.deployService(ctx, projectID, yamlBytes)
}

func (p *App) deployService(ctx context.Context, projectID string, yamlBytes []byte) (*serving.Service, error) {
	svc, err := serving.Parse(yamlBytes)
	if err != nil {
		return nil, err
	}
	// Validate, then resolve, then replace: a spec the manager would reject
	// or a model that does not exist (serving.ErrModelNotFound) answers
	// before the running version is stopped.
	if err := p.serving.manager.Validate(*svc); err != nil {
		return nil, err
	}
	model, err := p.resolveServiceModel(ctx, projectID, svc.Spec.Model)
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

// resolveServiceModel resolves ref in projectID and, for a driver that
// serves from a host folder, locates that folder.
func (p *App) resolveServiceModel(ctx context.Context, projectID string, ref serving.ModelRef) (serving.ResolvedModel, error) {
	m, err := p.resolver.Resolve(ctx, projectID, ref)
	if err != nil {
		return serving.ResolvedModel{}, err
	}
	model := serving.ResolvedModel{RunID: m.RunID, Key: m.Key}
	if p.serving.manager.ModelTarget() == serving.ModelTargetLocal {
		if model.LocalPath, err = p.resolver.LocalPath(ctx, m); err != nil {
			return serving.ResolvedModel{}, err
		}
	}
	return model, nil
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
	_, err = p.DeployService(ctx, projectID, []byte(rec.YAML))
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
