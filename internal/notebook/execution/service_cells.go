package execution

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/execution/jupyter"
)

// ExecutionCell is one code cell an execution runs or ran.
type ExecutionCell struct {
	Index   int    // position in the notebook, counting every cell from 0
	ID      string // nbformat cell id
	Source  string
	Outputs []jupyter.Output // what the execution produced; nil until it ended
}

// ExecutionCells is what an execution runs or ran. EditMode is empty for a
// whole notebook.
type ExecutionCells struct {
	EditMode string
	Cells    []ExecutionCell
}

// ExecutionCells returns the cells of an execution
// (docs/design/review-agent-executions.md): the code it will run, and once it
// ended also what that produced. They are read through the same loadCode as
// runExecution, so what a reviewer is shown before a run is what an approval
// runs, and after it what ran.
func (s *Service) ExecutionCells(ctx context.Context, projectID, id string) (*ExecutionCells, error) {
	exec, err := s.GetExecution(ctx, projectID, id)
	if err != nil {
		return nil, err
	}
	server, err := s.getRunningServer(ctx, projectID, exec.NotebookName)
	if err != nil {
		return nil, err
	}
	ended := executionEnded(exec.Status)
	doc, cells, err := s.loadCode(ctx, server, exec)
	if ended && isCode(err, ErrCodePathInvalid) {
		return nil, ErrNoResult
	}
	if err != nil {
		return nil, err
	}
	out := &ExecutionCells{EditMode: exec.EditMode}
	for _, i := range cells {
		cell := ExecutionCell{Index: i, ID: doc.Cells[i].ID, Source: doc.Cells[i].Source.String()}
		if ended {
			cell.Outputs = doc.Cells[i].Outputs
		}
		out.Cells = append(out.Cells, cell)
	}
	return out, nil
}

// loadCode reads the document that holds exec's code and returns it with the
// indexes of the cells exec runs, after checking that their source is the one
// that was requested (SourceSHA256). That document is the result notebook,
// where a cell execution's code is staged on request, except for a whole
// notebook that has not ended: it runs from the notebook itself.
func (s *Service) loadCode(ctx context.Context, server *notebook.NotebookServer, exec *NotebookExecution) (*jupyter.Notebook, []int, error) {
	path := exec.ResultPath
	if exec.Kind == KindNotebook && !executionEnded(exec.Status) {
		path = exec.NotebookPath
	}
	doc, _, err := s.deps.Gateway.ReadNotebook(ctx, server, path)
	if err != nil {
		return nil, nil, err
	}
	cells := doc.CodeCellIndexes()
	if exec.Kind == KindCell {
		cells = slices.DeleteFunc(cells, func(i int) bool { return i != exec.CellIndex })
	}
	if sourceHash(doc, cells) != exec.SourceSHA256 {
		return nil, nil, newErr(ErrCodeContentConflict, false, "%s no longer has the code this execution was requested with; a new request runs its current code", path)
	}
	return doc, cells, nil
}

// sourceHash identifies the code of cells: the sha256 of their sources as a
// JSON array, so moving a line between cells changes it. Outputs and
// markdown don't count.
func sourceHash(doc *jupyter.Notebook, cells []int) string {
	sources := make([]string, 0, len(cells))
	for _, i := range cells {
		sources = append(sources, doc.Cells[i].Source.String())
	}
	raw, _ := json.Marshal(sources) // a []string always encodes
	return SHA256Hex(raw)
}
