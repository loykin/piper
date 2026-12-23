package execution

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/execution/jupyter"
)

// CodeCell is one code cell an execution runs.
type CodeCell struct {
	Index  int    // position in the notebook, counting every cell from 0
	ID     string // nbformat cell id
	Source string
}

// Code is what an execution runs. EditMode is empty for a whole notebook.
type Code struct {
	EditMode string
	Cells    []CodeCell
}

// ExecutionCode returns the code an execution awaiting approval would run
// (docs/design/jupyter-mcp-execution.md §9.3). It is read through the same
// loadCode as runExecution, so what a reviewer is shown is what an approval
// runs: code that changed in between is an ErrCodeContentConflict here and
// there. In any other status there is nothing to decide: ErrCodeStatusConflict.
func (s *Service) ExecutionCode(ctx context.Context, projectID, id string) (*Code, error) {
	exec, err := s.GetExecution(ctx, projectID, id)
	if err != nil {
		return nil, err
	}
	if exec.Status != StatusAwaitingApproval {
		return nil, errNotAwaitingApproval(exec)
	}
	server, err := s.getRunningServer(ctx, projectID, exec.NotebookName)
	if err != nil {
		return nil, err
	}
	doc, cells, err := s.loadCode(ctx, server, exec)
	if err != nil {
		return nil, err
	}
	code := &Code{EditMode: exec.EditMode}
	for _, i := range cells {
		code.Cells = append(code.Cells, CodeCell{Index: i, ID: doc.Cells[i].ID, Source: doc.Cells[i].Source.String()})
	}
	return code, nil
}

// loadCode reads the document exec runs (the staged result notebook of a cell
// execution, the notebook itself otherwise) and returns it with the indexes
// of the cells to run, after checking that their source is the one that was
// requested (SourceSHA256).
func (s *Service) loadCode(ctx context.Context, server *notebook.NotebookServer, exec *NotebookExecution) (*jupyter.Notebook, []int, error) {
	path := exec.NotebookPath
	if exec.Kind == KindCell {
		path = exec.ResultPath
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
