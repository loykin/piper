package execution

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/loykin/piper/internal/notebook"
	"github.com/loykin/piper/internal/notebook/execution/jupyter"
)

// runExecution is the async body of one NotebookExecution run (design doc
// §6.1 steps 5-12 for "notebook" kind; §6.2 for "cell" kind, whose cell
// was already staged at exec.ResultPath by
// service.go's stageCellExecution). ctx is derived from Service's
// long-lived background context via dispatch, and is cancelled either by
// CancelExecution or by Service shutdown — never by the HTTP request that
// triggered this run. From here on this is the only writer of exec's row.
func (s *Service) runExecution(ctx context.Context, exec *NotebookExecution) {
	release, err := s.scheduler.AcquireNotebookSlot(ctx, exec.ProjectID, exec.NotebookName)
	if err != nil {
		s.finishExecution(exec, StatusCancelled, ErrCodeExecutionCancelled, "cancelled while waiting for a run slot")
		return
	}
	defer release()

	if ctx.Err() != nil {
		s.finishExecution(exec, StatusCancelled, ErrCodeExecutionCancelled, "cancelled before starting")
		return
	}

	limits := s.scheduler.Limits()
	runCtx, cancelTimeout := context.WithTimeout(ctx, limits.ExecutionTimeout)
	defer cancelTimeout()

	now := s.deps.Now()
	exec.Status = StatusRunning
	exec.StartedAt = &now
	exec.UpdatedAt = now
	if err := s.deps.Repo.UpdateExecution(context.Background(), exec); err != nil {
		slog.Error("execution: failed to mark running", "execution_id", exec.ID, "err", err)
		return
	}
	s.publish(exec.ProjectID, "notebook.execution.started", execFields(exec))

	// A cancel makes whatever is being prepared fail; it is still a cancel.
	fail := func(code, message string) {
		if ctx.Err() != nil {
			s.finishExecution(exec, StatusCancelled, ErrCodeExecutionCancelled, "cancelled before its code started")
			return
		}
		s.finishExecution(exec, StatusFailed, code, message)
	}

	server, err := s.deps.Notebooks.Get(runCtx, exec.ProjectID, exec.NotebookName)
	if err != nil || server == nil || server.Status != notebook.StatusRunning {
		fail(ErrCodeNotebookNotRunning, "notebook server is not running")
		return
	}

	// Before the kernel: code that is not what was requested starts nothing.
	doc, cellIndexes, err := s.loadCode(runCtx, server, exec)
	if isCode(err, ErrCodeContentConflict) {
		s.finishExecution(exec, StatusConflicted, ErrCodeContentConflict, "nothing ran: "+err.Error())
		return
	}
	if err != nil {
		fail(ErrCodeRuntimeUnavailable, "could not load working document")
		return
	}

	if exec.Kind == KindNotebook {
		exec.BaseContentHash = doc.ContentHash()
	}

	// The result holds only what this execution produces: a cell it does not
	// reach must not keep an earlier run's output.
	for _, idx := range cellIndexes {
		doc.Cells[idx].Outputs = nil
		doc.Cells[idx].ExecutionCount = nil
	}

	kernelID, err := s.deps.Gateway.OpenKernel(runCtx, server, exec.NotebookPath)
	if err != nil {
		fail(ErrCodeKernelUnavailable, "could not start a kernel: "+err.Error())
		return
	}

	releaseKernel, err := s.scheduler.AcquireKernelLock(runCtx, kernelID)
	if err != nil {
		s.finishExecution(exec, StatusCancelled, ErrCodeExecutionCancelled, "cancelled waiting for kernel")
		return
	}
	defer releaseKernel()

	channel, err := s.deps.Gateway.OpenChannel(runCtx, server, kernelID, exec.ID)
	if err != nil {
		fail(ErrCodeKernelUnavailable, "could not open kernel channel")
		return
	}
	defer func() { _ = channel.Close() }()

	exec.TotalCells = len(cellIndexes)
	exec.CurrentCell = 0
	_ = s.deps.Repo.UpdateExecution(context.Background(), exec)

	cellFailed := false
	lastProgress := time.Time{}
	for i, idx := range cellIndexes {
		cell := &doc.Cells[idx]
		sink := &collectingSink{limit: limits.InlineOutputBytes}
		cellCtx, cancelCell := context.WithTimeout(runCtx, limits.CellTimeout)
		result, execErr := channel.ExecuteCell(cellCtx, cell.Source.String(), sink)
		stopped := cellCtx.Err() != nil
		cancelCell()
		cell.Outputs = sink.outputs

		if execErr != nil {
			if ctx.Err() != nil {
				exec.Status = StatusCancelling
				exec.UpdatedAt = s.deps.Now()
				_ = s.deps.Repo.UpdateExecution(context.Background(), exec)
			}
			if stopped && result != nil && result.Started {
				interruptCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				_ = s.deps.Gateway.InterruptKernel(interruptCtx, server, kernelID)
				cancel()
			}
			_ = s.saveResult(context.Background(), server, exec, doc)
			switch {
			case ctx.Err() != nil:
				s.finishExecution(exec, StatusCancelled, ErrCodeExecutionCancelled, "execution cancelled")
			case runCtx.Err() != nil:
				s.finishExecution(exec, StatusTimedOut, ErrCodeExecutionTimeout, "execution timed out")
			case stopped:
				s.finishExecution(exec, StatusTimedOut, ErrCodeExecutionTimeout, fmt.Sprintf("cell %d timed out", i))
			default:
				s.finishExecution(exec, StatusFailed, ErrCodeKernelDied, "lost communication with the kernel")
			}
			return
		}

		ec := result.ExecutionCount
		cell.ExecutionCount = &ec
		exec.CurrentCell = i + 1
		if time.Since(lastProgress) > time.Second || i == len(cellIndexes)-1 {
			exec.UpdatedAt = s.deps.Now()
			_ = s.deps.Repo.UpdateExecution(context.Background(), exec)
			s.publish(exec.ProjectID, "notebook.execution.progress", execFields(exec))
			lastProgress = time.Now()
		}
		if result.Status != "ok" {
			cellFailed = true
			if result.Status == "error" {
				exec.ErrorMessage = truncateStr(result.ErrorName+": "+result.ErrorValue, 500)
			} else {
				exec.ErrorMessage = "the cell did not run because another cell on the kernel failed or was stopped"
			}
			break
		}
	}

	if err := s.saveResult(context.Background(), server, exec, doc); err != nil {
		s.finishExecution(exec, StatusFailed, ErrCodeRuntimeUnavailable, "failed to save result notebook")
		return
	}

	if cellFailed {
		s.finishExecution(exec, StatusFailed, "", exec.ErrorMessage)
		return
	}

	err = s.writeBack(context.Background(), server, exec, doc)
	if isCode(err, ErrCodeContentConflict) {
		s.finishExecution(exec, StatusConflicted, ErrCodeContentConflict, err.Error()+"; result preserved at result_path")
		return
	}
	if err != nil {
		s.finishExecution(exec, StatusFailed, ErrCodeRuntimeUnavailable, "failed to finalize notebook")
		return
	}
	s.finishExecution(exec, StatusSucceeded, "", "")
}

// saveResult writes doc to exec.ResultPath — the recovery copy design doc
// §6.1 step 10 requires exist before any conditional write-back to the
// original.
func (s *Service) saveResult(ctx context.Context, server *notebook.NotebookServer, exec *NotebookExecution, doc *jupyter.Notebook) error {
	return s.deps.Gateway.SaveNotebook(ctx, server, exec.ResultPath, doc)
}

// writeBack puts the result into the notebook (design doc §6.1 step 11, §6.2):
// the whole document, or a cell execution's one cell into the notebook as it is
// now. It answers ErrCodeContentConflict and writes nothing when what it would
// overwrite is not what exec.BaseContentHash says.
func (s *Service) writeBack(ctx context.Context, server *notebook.NotebookServer, exec *NotebookExecution, result *jupyter.Notebook) error {
	current, hash, err := s.deps.Gateway.ReadNotebook(ctx, server, exec.NotebookPath)
	if isCode(err, ErrCodePathInvalid) {
		if exec.BaseContentHash != "" {
			return newErr(ErrCodeContentConflict, false, "the notebook no longer exists")
		}
		current, err = jupyter.EmptyNotebook(), nil // create_if_missing
	}
	if err != nil {
		return err
	}

	switch {
	case exec.Kind == KindNotebook:
		if hash != exec.BaseContentHash {
			return newErr(ErrCodeContentConflict, false, "the notebook changed while it ran")
		}
		current = result
	case exec.EditMode == CellEditAppend:
		current.Cells = append(current.Cells, result.Cells[0])
	default:
		cell := result.Cells[0]
		i := current.CodeCell(cell.ID)
		if i < 0 || sourceHash(current, []int{i}) != exec.BaseContentHash {
			return newErr(ErrCodeContentConflict, false, "the cell to replace changed since this execution was requested")
		}
		current.Cells[i].Source = cell.Source
		current.Cells[i].Outputs = cell.Outputs
		current.Cells[i].ExecutionCount = cell.ExecutionCount
	}
	return s.deps.Gateway.SaveNotebook(ctx, server, exec.NotebookPath, current)
}

// finishExecution transitions exec to a terminal status and persists it
// using a fresh, non-cancelled context — runCtx/ctx may already be Done by
// the time this is called (execution_timeout or an explicit cancel), and a
// cancelled context must not be used for the final write that has to
// succeed regardless.
func (s *Service) finishExecution(exec *NotebookExecution, status, code, message string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	now := s.deps.Now()
	exec.Status = status
	if code != "" {
		exec.ErrorCode = code
	}
	if message != "" {
		exec.ErrorMessage = message
	}
	exec.FinishedAt = &now
	exec.UpdatedAt = now
	if err := s.deps.Repo.UpdateExecution(ctx, exec); err != nil {
		slog.Error("execution: failed to persist final status", "execution_id", exec.ID, "status", status, "err", err)
	}

	eventType := "notebook.execution.failed"
	switch status {
	case StatusSucceeded:
		eventType = "notebook.execution.succeeded"
	case StatusCancelled:
		eventType = "notebook.execution.cancelled"
	case StatusConflicted:
		eventType = "notebook.execution.conflicted"
	}
	s.publish(exec.ProjectID, eventType, execFields(exec))
}

// collectingSink implements jupyter.OutputSink, buffering outputs for one
// cell up to limit bytes (notebook_execution.inline_output_bytes, design
// doc §5.3/§11.1) before appending a truncation marker and dropping the
// rest. The kernel sends one stream in many messages; they are one output of
// the document, as when JupyterLab saves it.
type collectingSink struct {
	outputs   []jupyter.Output
	bytes     int
	limit     int
	truncated bool
}

func (c *collectingSink) OnOutput(o jupyter.Output) {
	if c.truncated {
		return
	}
	raw, _ := json.Marshal(o)
	if c.bytes+len(raw) > c.limit {
		c.truncated = true
		c.outputs = append(c.outputs, jupyter.Output{
			OutputType: "stream",
			Name:       "stderr",
			Text:       jupyter.NewSource("[piper] output truncated: exceeded inline_output_bytes limit\n"),
		})
		return
	}
	c.bytes += len(raw)
	if n := len(c.outputs); n > 0 && o.OutputType == "stream" && c.outputs[n-1].OutputType == "stream" && c.outputs[n-1].Name == o.Name {
		c.outputs[n-1].Text = append(c.outputs[n-1].Text, o.Text...)
		return
	}
	c.outputs = append(c.outputs, o)
}

func (c *collectingSink) OnClearOutput() {
	c.outputs = nil
	c.bytes = 0
	c.truncated = false
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
