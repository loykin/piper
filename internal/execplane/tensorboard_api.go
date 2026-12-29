package execplane

import (
	"context"

	"github.com/loykin/piper/internal/artifact"
	"github.com/loykin/piper/internal/tensorboard"
)

// startTensorBoard starts the TensorBoard yamlBytes describes. Nothing is written for a
// YAML the runtime refuses or logs that do not exist.
func (p *App) startTensorBoard(ctx context.Context, projectID string, yamlBytes []byte) (*tensorboard.TensorBoard, error) {
	spec, err := tensorboard.Parse(yamlBytes)
	if err != nil {
		return nil, err
	}
	logs, err := p.tensorBoardLogs(ctx, projectID, spec, *spec.Spec.Logs.FromArtifact)
	if err != nil {
		return nil, err
	}
	return p.tensorboards.Start(ctx, projectID, spec, logs, string(yamlBytes))
}

// restartTensorBoard starts tb again with the run it shows, not the YAML's "latest".
func (p *App) restartTensorBoard(ctx context.Context, tb *tensorboard.TensorBoard) error {
	spec, err := tensorboard.Parse([]byte(tb.YAML))
	if err != nil {
		return err
	}
	ref := *spec.Spec.Logs.FromArtifact
	ref.Run = tb.RunID
	logs, err := p.tensorBoardLogs(ctx, tb.ProjectID, spec, ref)
	if err != nil {
		return err
	}
	return p.tensorboards.Restart(ctx, tb, spec, logs.Folder)
}

// tensorBoardLogs checks spec against the runtime and plans how its program gets the
// folder ref names.
func (p *App) tensorBoardLogs(ctx context.Context, projectID string, spec *tensorboard.Manifest, ref artifact.Ref) (tensorboard.Source, error) {
	if err := p.tensorboards.Validate(projectID, spec); err != nil {
		return tensorboard.Source{}, err
	}
	stored, err := p.resolver.Artifact(ctx, projectID, ref)
	if err != nil {
		return tensorboard.Source{}, err
	}
	folder, err := p.access.planFolder(ctx, projectID, stored.Key)
	if err != nil {
		return tensorboard.Source{}, err
	}
	return tensorboard.Source{RunID: stored.RunID, Folder: folder}, nil
}
