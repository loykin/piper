package execution

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/loykin/piper/internal/notebook/execution/jupyter"
)

// recordRuns makes the harness's kernel record the code it is given.
func (h *harness) recordRuns() func() []string {
	var mu sync.Mutex
	var ran []string
	h.gateway.executeFn = func(_ context.Context, code string, _ jupyter.OutputSink) (*jupyter.ExecuteResult, error) {
		mu.Lock()
		defer mu.Unlock()
		ran = append(ran, code)
		return &jupyter.ExecuteResult{Status: "ok", ExecutionCount: 1}, nil
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), ran...)
	}
}

// An approval runs exactly the code its reviewer was shown, for every kind
// of request. Replacing a cell that is not the last one used to run the last
// one instead.
func TestApprovedExecutionRunsTheCodeShown(t *testing.T) {
	cases := map[string]struct {
		req  CreateExecutionRequest
		want ExecutionCells
	}{
		"replace the first of three cells": {
			req: CreateExecutionRequest{Kind: KindCell, Path: "nb.ipynb", Edit: &CellEdit{Mode: CellEditReplace, CellID: "cell-0", Code: "new()\n"}},
			want: ExecutionCells{EditMode: CellEditReplace, Cells: []ExecutionCell{
				{Index: 0, ID: "cell-0", Source: "new()\n"},
			}},
		},
		"append": {
			req:  CreateExecutionRequest{Kind: KindCell, Path: "nb.ipynb", Edit: &CellEdit{Mode: CellEditAppend, Code: "tail()"}},
			want: ExecutionCells{EditMode: CellEditAppend, Cells: []ExecutionCell{{Index: 3, Source: "tail()"}}},
		},
		"the whole notebook": {
			req: CreateExecutionRequest{Kind: KindNotebook, Path: "nb.ipynb"},
			want: ExecutionCells{Cells: []ExecutionCell{
				{Index: 0, ID: "cell-0", Source: "x = 0"},
				{Index: 1, ID: "cell-1", Source: "x = 1"},
				{Index: 2, ID: "cell-2", Source: "x = 2"},
			}},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, PolicyApprovalRequired)
			h.seedNotebook("nb.ipynb", 3)
			ran := h.recordRuns()
			exec, _, err := h.svc.CreateExecution(t.Context(), memberActor, testProject, testNotebook, tc.req, "")
			if err != nil {
				t.Fatal(err)
			}
			shown, err := h.svc.ExecutionCells(t.Context(), testProject, exec.ID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.req.Kind == KindCell && tc.req.Edit.Mode == CellEditAppend {
				tc.want.Cells[0].ID = shown.Cells[0].ID // generated
			}
			if !reflect.DeepEqual(*shown, tc.want) {
				t.Fatalf("shown = %+v, want %+v", *shown, tc.want)
			}
			if err := h.svc.ApproveExecution(t.Context(), adminActor, testProject, testNotebook, exec.ID); err != nil {
				t.Fatal(err)
			}
			if final := waitTerminal(t, h.svc, testProject, exec.ID, 2*time.Second); final.Status != StatusSucceeded {
				t.Fatalf("ended %s (%s)", final.Status, final.ErrorMessage)
			}
			var want []string
			for _, cell := range shown.Cells {
				want = append(want, cell.Source)
			}
			if got := ran(); !reflect.DeepEqual(got, want) {
				t.Fatalf("ran %q, shown %q", got, want)
			}
		})
	}
}

// Code that changes after the request — the staged document of a cell
// execution or the notebook itself — is neither shown nor run.
func TestChangedCodeIsNotRun(t *testing.T) {
	for name, req := range map[string]CreateExecutionRequest{
		"cell":     {Kind: KindCell, Path: "nb.ipynb", Edit: &CellEdit{Mode: CellEditAppend, Code: "safe()"}},
		"notebook": {Kind: KindNotebook, Path: "nb.ipynb"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, PolicyApprovalRequired)
			h.seedNotebook("nb.ipynb", 1)
			ran := h.recordRuns()
			exec, _, err := h.svc.CreateExecution(t.Context(), memberActor, testProject, testNotebook, req, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h.svc.ExecutionCells(t.Context(), testProject, exec.ID); err != nil {
				t.Fatal(err)
			}

			path := exec.NotebookPath
			if req.Kind == KindCell {
				path = exec.ResultPath
			}
			doc, _, err := h.gateway.ReadNotebook(t.Context(), nil, path)
			if err != nil {
				t.Fatal(err)
			}
			doc.Cells[len(doc.Cells)-1].Source = jupyter.NewSource("swapped()")
			h.gateway.putDoc(path, doc)

			if _, err := h.svc.ExecutionCells(t.Context(), testProject, exec.ID); !isCode(err, ErrCodeContentConflict) {
				t.Fatalf("ExecutionCells = %v, want content_conflict", err)
			}
			if err := h.svc.ApproveExecution(t.Context(), adminActor, testProject, testNotebook, exec.ID); err != nil {
				t.Fatal(err)
			}
			final := waitTerminal(t, h.svc, testProject, exec.ID, 2*time.Second)
			if final.Status != StatusConflicted || final.ErrorCode != ErrCodeContentConflict {
				t.Fatalf("ended %s/%s, want conflicted/content_conflict", final.Status, final.ErrorCode)
			}
			if got := ran(); len(got) != 0 {
				t.Fatalf("ran %q after the code changed", got)
			}
			if len(h.gateway.kernels) != 0 {
				t.Fatal("a kernel was started for a run that was refused")
			}
		})
	}
}

// printThen prints each cell's code; the cell equal to failAt then fails.
func printThen(failAt string) func(context.Context, string, jupyter.OutputSink) (*jupyter.ExecuteResult, error) {
	return func(_ context.Context, code string, sink jupyter.OutputSink) (*jupyter.ExecuteResult, error) {
		sink.OnOutput(printed(code)[0])
		if code == failAt {
			return &jupyter.ExecuteResult{Status: "error", ExecutionCount: 1, ErrorName: "ValueError", ErrorValue: "no"}, nil
		}
		return &jupyter.ExecuteResult{Status: "ok", ExecutionCount: 1}, nil
	}
}

func printed(code string) []jupyter.Output {
	return []jupyter.Output{{OutputType: "stream", Name: "stdout", Text: jupyter.NewSource("ran " + code)}}
}

// An ended execution shows its code with what it produced. A cell it never
// reached shows no output, although the notebook held one from before.
func TestCellsOfAnEndedExecution(t *testing.T) {
	notebookReq := CreateExecutionRequest{Kind: KindNotebook, Path: "nb.ipynb"}
	cellReq := CreateExecutionRequest{Kind: KindCell, Path: "nb.ipynb", Edit: &CellEdit{Mode: CellEditReplace, CellID: "cell-1", Code: "new()"}}
	hang := func(ctx context.Context, code string, sink jupyter.OutputSink) (*jupyter.ExecuteResult, error) {
		sink.OnOutput(printed(code)[0])
		<-ctx.Done()
		return &jupyter.ExecuteResult{Started: true}, ctx.Err()
	}
	cases := map[string]struct {
		req     CreateExecutionRequest
		execute func(context.Context, string, jupyter.OutputSink) (*jupyter.ExecuteResult, error)
		cancel  bool
		edit    bool // someone edits the notebook meanwhile
		status  string
		want    []ExecutionCell
	}{
		"notebook succeeded": {req: notebookReq, execute: printThen(""), status: StatusSucceeded, want: []ExecutionCell{
			{Index: 0, ID: "cell-0", Source: "x = 0", Outputs: printed("x = 0")},
			{Index: 1, ID: "cell-1", Source: "x = 1", Outputs: printed("x = 1")},
			{Index: 2, ID: "cell-2", Source: "x = 2", Outputs: printed("x = 2")},
		}},
		"notebook failed": {req: notebookReq, execute: printThen("x = 1"), status: StatusFailed, want: []ExecutionCell{
			{Index: 0, ID: "cell-0", Source: "x = 0", Outputs: printed("x = 0")},
			{Index: 1, ID: "cell-1", Source: "x = 1", Outputs: printed("x = 1")},
			{Index: 2, ID: "cell-2", Source: "x = 2"},
		}},
		"notebook timed out": {req: notebookReq, execute: hang, status: StatusTimedOut, want: []ExecutionCell{
			{Index: 0, ID: "cell-0", Source: "x = 0", Outputs: printed("x = 0")},
			{Index: 1, ID: "cell-1", Source: "x = 1"},
			{Index: 2, ID: "cell-2", Source: "x = 2"},
		}},
		"notebook conflicted": {req: notebookReq, execute: printThen(""), edit: true, status: StatusConflicted, want: []ExecutionCell{
			{Index: 0, ID: "cell-0", Source: "x = 0", Outputs: printed("x = 0")},
			{Index: 1, ID: "cell-1", Source: "x = 1", Outputs: printed("x = 1")},
			{Index: 2, ID: "cell-2", Source: "x = 2", Outputs: printed("x = 2")},
		}},
		"cell succeeded": {req: cellReq, execute: printThen(""), status: StatusSucceeded, want: []ExecutionCell{
			{Index: 1, ID: "cell-1", Source: "new()", Outputs: printed("new()")},
		}},
		"cell failed": {req: cellReq, execute: printThen("new()"), status: StatusFailed, want: []ExecutionCell{
			{Index: 1, ID: "cell-1", Source: "new()", Outputs: printed("new()")},
		}},
		"cell cancelled": {req: cellReq, execute: hang, cancel: true, status: StatusCancelled, want: []ExecutionCell{
			{Index: 1, ID: "cell-1", Source: "new()", Outputs: printed("new()")},
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, PolicyAllowed)
			h.seedNotebook("nb.ipynb", 3)
			doc, _, err := h.gateway.ReadNotebook(t.Context(), nil, "nb.ipynb")
			if err != nil {
				t.Fatal(err)
			}
			yesterday := 7
			for i := range doc.Cells {
				doc.Cells[i].Outputs = printed("yesterday")
				doc.Cells[i].ExecutionCount = &yesterday
			}
			h.gateway.putDoc("nb.ipynb", doc)
			started := make(chan struct{})
			var once sync.Once
			h.gateway.executeFn = func(ctx context.Context, code string, sink jupyter.OutputSink) (*jupyter.ExecuteResult, error) {
				once.Do(func() {
					if tc.edit {
						h.seedNotebook("nb.ipynb", 1)
					}
					close(started)
				})
				return tc.execute(ctx, code, sink)
			}

			exec, _, err := h.svc.CreateExecution(t.Context(), memberActor, testProject, testNotebook, tc.req, "")
			if err != nil {
				t.Fatal(err)
			}
			if tc.cancel {
				<-started
				running, err := h.svc.ExecutionCells(t.Context(), testProject, exec.ID)
				if err != nil || running.Cells[0].Outputs != nil {
					t.Fatalf("cells while running = %+v (err %v), want no outputs", running, err)
				}
				if err := h.svc.CancelExecution(t.Context(), memberActor, testProject, testNotebook, exec.ID); err != nil {
					t.Fatal(err)
				}
			}
			if final := waitTerminal(t, h.svc, testProject, exec.ID, 4*time.Second); final.Status != tc.status {
				t.Fatalf("ended %s (%s), want %s", final.Status, final.ErrorMessage, tc.status)
			}
			got, err := h.svc.ExecutionCells(t.Context(), testProject, exec.ID)
			if err != nil {
				t.Fatal(err)
			}
			// The document always carries an outputs array; an empty one is no output.
			for i := range got.Cells {
				if len(got.Cells[i].Outputs) == 0 {
					got.Cells[i].Outputs = nil
				}
			}
			if !reflect.DeepEqual(got.Cells, tc.want) {
				t.Fatalf("cells = %+v, want %+v", got.Cells, tc.want)
			}

			// The result is a file the notebook's user can write.
			doc, _, err = h.gateway.ReadNotebook(t.Context(), nil, exec.ResultPath)
			if err != nil {
				t.Fatal(err)
			}
			doc.Cells[0].Source = jupyter.NewSource("swapped()")
			h.gateway.putDoc(exec.ResultPath, doc)
			if _, err := h.svc.ExecutionCells(t.Context(), testProject, exec.ID); !isCode(err, ErrCodeContentConflict) {
				t.Fatalf("cells of a changed result = %v, want content_conflict", err)
			}
		})
	}
}

// A cell execution writes its own cell into the notebook as it is when the cell
// has run, so nothing that happens to other cells while it waits for approval
// gets in its way or is lost. It conflicts only over the cell it replaces.
func TestCellExecutionWritesOnlyItsCell(t *testing.T) {
	appendCell := func(code string) CreateExecutionRequest {
		return CreateExecutionRequest{Kind: KindCell, Path: "nb.ipynb", CreateIfMissing: true, Edit: &CellEdit{Mode: CellEditAppend, Code: code}}
	}
	replace := func(id, code string) CreateExecutionRequest {
		return CreateExecutionRequest{Kind: KindCell, Path: "nb.ipynb", Edit: &CellEdit{Mode: CellEditReplace, CellID: id, Code: code}}
	}
	whole := CreateExecutionRequest{Kind: KindNotebook, Path: "nb.ipynb"}
	edit := func(change func(*jupyter.Notebook)) func(*testing.T, *harness) {
		return func(t *testing.T, h *harness) {
			doc, _, err := h.gateway.ReadNotebook(t.Context(), nil, "nb.ipynb")
			if err != nil {
				t.Fatal(err)
			}
			change(doc)
			h.gateway.putDoc("nb.ipynb", doc)
		}
	}
	cases := map[string]struct {
		cells     int // in the notebook at first; none: it does not exist
		reqs      []CreateExecutionRequest
		meanwhile func(*testing.T, *harness) // between the requests and the approvals
		status    string                     // of the last one; the others succeed
		want      []string                   // the notebook's cells afterwards; nil: it does not exist
	}{
		"two appends":                     {cells: 1, reqs: []CreateExecutionRequest{appendCell("a"), appendCell("b")}, status: StatusSucceeded, want: []string{"x = 0", "a", "b"}},
		"two appends create the notebook": {reqs: []CreateExecutionRequest{appendCell("a"), appendCell("b")}, status: StatusSucceeded, want: []string{"a", "b"}},
		"two replaced cells":              {cells: 2, reqs: []CreateExecutionRequest{replace("cell-0", "a"), replace("cell-1", "b")}, status: StatusSucceeded, want: []string{"a", "b"}},
		"the same cell twice":             {cells: 2, reqs: []CreateExecutionRequest{replace("cell-0", "a"), replace("cell-0", "b")}, status: StatusConflicted, want: []string{"a", "x = 1"}},
		"the notebook twice":              {cells: 2, reqs: []CreateExecutionRequest{whole, whole}, status: StatusSucceeded, want: []string{"x = 0", "x = 1"}},
		"a person edits another cell": {cells: 2, reqs: []CreateExecutionRequest{replace("cell-1", "b")}, status: StatusSucceeded, want: []string{"mine", "b"},
			meanwhile: edit(func(doc *jupyter.Notebook) { doc.Cells[0].Source = jupyter.NewSource("mine") })},
		"a person inserts a cell above": {cells: 1, reqs: []CreateExecutionRequest{replace("cell-0", "b")}, status: StatusSucceeded, want: []string{"mine", "b"},
			meanwhile: edit(func(doc *jupyter.Notebook) {
				doc.AppendCodeCell("mine", "mine")
				doc.Cells[0], doc.Cells[1] = doc.Cells[1], doc.Cells[0]
			})},
		"a person edits the cell to replace": {cells: 1, reqs: []CreateExecutionRequest{replace("cell-0", "b")}, status: StatusConflicted, want: []string{"mine"},
			meanwhile: edit(func(doc *jupyter.Notebook) { doc.Cells[0].Source = jupyter.NewSource("mine") })},
		"a person deletes the cell to replace": {cells: 2, reqs: []CreateExecutionRequest{replace("cell-0", "b")}, status: StatusConflicted, want: []string{"x = 1"},
			meanwhile: edit(func(doc *jupyter.Notebook) { doc.Cells = doc.Cells[1:] })},
		"a person deletes the notebook": {cells: 1, reqs: []CreateExecutionRequest{appendCell("a")}, status: StatusConflicted,
			meanwhile: func(_ *testing.T, h *harness) {
				h.gateway.mu.Lock()
				defer h.gateway.mu.Unlock()
				delete(h.gateway.docs, "nb.ipynb")
			}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, PolicyApprovalRequired)
			if tc.cells > 0 {
				h.seedNotebook("nb.ipynb", tc.cells)
			}
			h.gateway.executeFn = printThen("")
			var ids []string
			for _, req := range tc.reqs {
				exec, _, err := h.svc.CreateExecution(t.Context(), memberActor, testProject, testNotebook, req, "")
				if err != nil {
					t.Fatal(err)
				}
				ids = append(ids, exec.ID)
			}
			if tc.meanwhile != nil {
				tc.meanwhile(t, h)
			}
			for i, id := range ids {
				if err := h.svc.ApproveExecution(t.Context(), adminActor, testProject, testNotebook, id); err != nil {
					t.Fatal(err)
				}
				want := StatusSucceeded
				if i == len(ids)-1 {
					want = tc.status
				}
				if final := waitTerminal(t, h.svc, testProject, id, 2*time.Second); final.Status != want {
					t.Fatalf("execution %d ended %s (%s), want %s", i, final.Status, final.ErrorMessage, want)
				}
				// What ran and its output stay readable either way.
				cells, err := h.svc.ExecutionCells(t.Context(), testProject, id)
				if err != nil || len(cells.Cells[0].Outputs) != 1 {
					t.Fatalf("cells of execution %d = %+v (err %v)", i, cells, err)
				}
			}
			doc, _, err := h.gateway.ReadNotebook(t.Context(), nil, "nb.ipynb")
			if tc.want == nil {
				if !isCode(err, ErrCodePathInvalid) {
					t.Fatalf("the deleted notebook is back: %+v (err %v)", doc, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, cell := range doc.Cells {
				got = append(got, cell.Source.String())
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("notebook = %q, want %q", got, tc.want)
			}
		})
	}
}

// An execution that ended before it ran has no result notebook, unless its
// cell was staged there on request: then its code is shown, without outputs.
func TestCellsOfADeniedExecution(t *testing.T) {
	h := newHarness(t, PolicyApprovalRequired)
	h.seedNotebook("nb.ipynb", 1)
	deny := func(req CreateExecutionRequest) (*ExecutionCells, error) {
		t.Helper()
		exec, _, err := h.svc.CreateExecution(t.Context(), memberActor, testProject, testNotebook, req, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := h.svc.DenyExecution(t.Context(), adminActor, testProject, testNotebook, exec.ID); err != nil {
			t.Fatal(err)
		}
		return h.svc.ExecutionCells(t.Context(), testProject, exec.ID)
	}
	if _, err := deny(CreateExecutionRequest{Kind: KindNotebook, Path: "nb.ipynb"}); !errors.Is(err, ErrNoResult) {
		t.Fatalf("cells of a denied notebook = %v, want ErrNoResult", err)
	}
	cells, err := deny(CreateExecutionRequest{Kind: KindCell, Path: "nb.ipynb", Edit: &CellEdit{Mode: CellEditAppend, Code: "tail()"}})
	if err != nil || len(cells.Cells) != 1 || cells.Cells[0].Source != "tail()" || len(cells.Cells[0].Outputs) != 0 {
		t.Fatalf("cells of a denied cell = %+v (err %v), want its code without outputs", cells, err)
	}
}

// The pieces a kernel sends of one stream are one output; another stream or
// another kind of output starts a new one.
func TestStreamPiecesAreOneOutput(t *testing.T) {
	sink := &collectingSink{limit: 65536}
	for _, o := range [][2]string{{"stdout", "."}, {"stdout", ".\n"}, {"stderr", "warn"}, {"stdout", "end"}} {
		sink.OnOutput(jupyter.Output{OutputType: "stream", Name: o[0], Text: jupyter.NewSource(o[1])})
	}
	var got []string
	for _, o := range sink.outputs {
		got = append(got, o.Name+":"+o.Text.String())
	}
	if want := []string{"stdout:..\n", "stderr:warn", "stdout:end"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("outputs = %q, want %q", got, want)
	}
}
