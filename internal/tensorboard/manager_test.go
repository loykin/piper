package tensorboard

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/folderserver"
)

const valid = `apiVersion: piper/v1
kind: TensorBoard
metadata: {name: tb}
spec:
  logs: {from_artifact: {pipeline: p, step: s, artifact: a, run: r}}
  run: {command: [tensorboard]}
  driver: {}
`

func TestParse(t *testing.T) {
	if _, err := Parse([]byte(valid)); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string][2]string{
		"another kind":     {"kind: TensorBoard", "kind: ModelService"},
		"a bad name":       {"name: tb", "name: T_B"},
		"no logs":          {"logs: {from_artifact: {pipeline: p, step: s, artifact: a, run: r}}", "logs: {}"},
		"a service's logs": {"logs:", "model:"},
		"no command":       {"[tensorboard]", "[]"},
		"an empty prepare": {"run: {", "run: {prepare: [[a], []], "},
	} {
		if _, err := Parse([]byte(strings.Replace(valid, change[0], change[1], 1))); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

type oneRow struct {
	Repository
	tb     *TensorBoard
	writes int
}

func (r *oneRow) Create(_ context.Context, tb *TensorBoard) error { r.tb = tb; return nil }
func (r *oneRow) Get(context.Context, string, string) (*TensorBoard, error) {
	return r.tb, nil
}
func (r *oneRow) SetStatus(_ context.Context, _, _, status, reason string) error {
	r.tb.Status, r.tb.Reason = status, reason
	r.writes++
	return nil
}

type noStart struct{ folderserver.Driver }

func (noStart) Deploy(context.Context, folderserver.Spec, []folderserver.Server) (folderserver.Placement, error) {
	return folderserver.Placement{}, errors.New("no free port")
}

func TestAFailedStartKeepsItsReason(t *testing.T) {
	repo := &oneRow{}
	spec, err := Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewManager(repo, noStart{}, NewStatusSink(repo)).Start(context.Background(), "p", spec, Source{RunID: "r"}, valid); err == nil {
		t.Fatal("no error")
	}
	if repo.tb.Status != StatusFailed || repo.tb.Reason != "no free port" {
		t.Fatalf("row = %+v", repo.tb)
	}
}

// Drivers report a state again, and a failed one is stopped to clean up after it.
func TestStatusSinkWritesOnlyChanges(t *testing.T) {
	ctx := context.Background()
	repo := &oneRow{tb: &TensorBoard{Status: StatusStarting}}
	sink := NewStatusSink(repo)
	for i, status := range []string{StatusStarting, StatusRunning, StatusRunning, StatusFailed, StatusStopped} {
		if err := sink.Update(ctx, "p", "tb", status, ""); err != nil {
			t.Fatalf("report %d: %v", i, err)
		}
	}
	if repo.tb.Status != StatusFailed || repo.writes != 2 {
		t.Fatalf("status %s after %d writes, want failed after 2", repo.tb.Status, repo.writes)
	}
	repo.tb = nil
	if err := sink.Update(ctx, "p", "tb", StatusRunning, ""); !errors.Is(err, folderserver.ErrNotFound) {
		t.Fatalf("a report without a row: %v", err)
	}
}
