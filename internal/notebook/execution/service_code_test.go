package execution

import (
	"context"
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
		want Code
	}{
		"replace the first of three cells": {
			req: CreateExecutionRequest{Kind: KindCell, Path: "nb.ipynb", Edit: &CellEdit{Mode: CellEditReplace, CellID: "cell-0", Code: "new()\n"}},
			want: Code{EditMode: CellEditReplace, Cells: []CodeCell{
				{Index: 0, ID: "cell-0", Source: "new()\n"},
			}},
		},
		"append": {
			req:  CreateExecutionRequest{Kind: KindCell, Path: "nb.ipynb", Edit: &CellEdit{Mode: CellEditAppend, Code: "tail()"}},
			want: Code{EditMode: CellEditAppend, Cells: []CodeCell{{Index: 3, Source: "tail()"}}},
		},
		"the whole notebook": {
			req: CreateExecutionRequest{Kind: KindNotebook, Path: "nb.ipynb"},
			want: Code{Cells: []CodeCell{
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
			shown, err := h.svc.ExecutionCode(t.Context(), testProject, exec.ID)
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
			if _, err := h.svc.ExecutionCode(t.Context(), testProject, exec.ID); err != nil {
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

			if _, err := h.svc.ExecutionCode(t.Context(), testProject, exec.ID); !isCode(err, ErrCodeContentConflict) {
				t.Fatalf("ExecutionCode = %v, want content_conflict", err)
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
