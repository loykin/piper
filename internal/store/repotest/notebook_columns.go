package repotest

import (
	"context"
	"errors"
	"testing"

	"github.com/loykin/piper/internal/notebook"
)

// NotebookStatusReportSuite exercises notebook.Repository.ApplyStatusReport:
// it writes only the columns a report carries, returns the status it
// replaced, rejects a report from a runtime that does not own the row, and
// returns ErrNotFound for a missing row.
func NotebookStatusReportSuite(t *testing.T, repo notebook.Repository, projectID string) {
	t.Helper()
	ctx := context.Background()

	if err := repo.Create(ctx, &notebook.NotebookServer{ProjectID: projectID, Name: "nb-report", Status: notebook.StatusStarting,
		VolumeID: "vol-report", Env: "base", Reason: "old"}); err != nil {
		t.Fatal(err)
	}
	// What the Manager records after Start: the report must not revert it.
	if err := repo.SetRuntime(ctx, &notebook.NotebookServer{ProjectID: projectID, Name: "nb-report",
		RuntimeID: "rt-a", Token: "tok", Endpoint: "http://started", WorkDir: "/work"}); err != nil {
		t.Fatal(err)
	}

	prev, volID, err := repo.ApplyStatusReport(ctx, projectID, "nb-report", "rt-a", notebook.StatusReport{Status: notebook.StatusRunning, PID: 42})
	if err != nil {
		t.Fatalf("ApplyStatusReport: %v", err)
	}
	if prev != notebook.StatusStarting || volID != "vol-report" {
		t.Fatalf("ApplyStatusReport returned (%q, %q), want (%q, vol-report)", prev, volID, notebook.StatusStarting)
	}
	got, err := repo.Get(ctx, projectID, "nb-report")
	if err != nil || got == nil {
		t.Fatalf("get: %+v, %v", got, err)
	}
	if got.Status != notebook.StatusRunning || got.Reason != "" || got.PID != 42 ||
		got.Token != "tok" || got.RuntimeID != "rt-a" || got.Endpoint != "http://started" || got.WorkDir != "/work" || got.Env != "base" {
		t.Fatalf("after status report = %+v", got)
	}

	// A report without status leaves status and reason alone (e.g. the
	// Manager's stopping) and writes the fields it carries.
	if err := repo.SetStatus(ctx, projectID, "nb-report", notebook.StatusStopping, "user"); err != nil {
		t.Fatal(err)
	}
	prev, _, err = repo.ApplyStatusReport(ctx, projectID, "nb-report", "", notebook.StatusReport{Endpoint: "http://moved", WorkDir: "/work2", Token: "tok2", Env: "py"})
	if err != nil {
		t.Fatalf("ApplyStatusReport without status: %v", err)
	}
	if prev != notebook.StatusStopping {
		t.Fatalf("previous status = %q, want %q", prev, notebook.StatusStopping)
	}
	got, _ = repo.Get(ctx, projectID, "nb-report")
	if got.Status != notebook.StatusStopping || got.Reason != "user" || got.Endpoint != "http://moved" ||
		got.WorkDir != "/work2" || got.Token != "tok2" || got.Env != "py" || got.PID != 42 || got.RuntimeID != "rt-a" {
		t.Fatalf("after field-only report = %+v", got)
	}

	// A report from another runtime is rejected and writes nothing.
	if _, _, err := repo.ApplyStatusReport(ctx, projectID, "nb-report", "rt-b", notebook.StatusReport{Status: notebook.StatusFailed, Endpoint: "http://other"}); !errors.Is(err, notebook.ErrRuntimeMismatch) {
		t.Fatalf("report from a foreign runtime = %v, want ErrRuntimeMismatch", err)
	}
	got, _ = repo.Get(ctx, projectID, "nb-report")
	if got.Status != notebook.StatusStopping || got.Endpoint != "http://moved" {
		t.Fatalf("foreign report changed the row: %+v", got)
	}

	if _, _, err := repo.ApplyStatusReport(ctx, projectID, "nb-report-missing", "", notebook.StatusReport{Status: notebook.StatusRunning}); !errors.Is(err, notebook.ErrNotFound) {
		t.Fatalf("report on a missing row = %v, want ErrNotFound", err)
	}
}

// NotebookVolumeColumnsSuite exercises the column-scoped volume writes
// (SetWorkDir, SetRuntimeID): each changes only its column, so a status
// written meanwhile stays, and both return ErrNotFound for a missing row.
// Another project's id reads as missing and its writes change nothing.
func NotebookVolumeColumnsSuite(t *testing.T, vols notebook.VolumeRepository, projectID string) {
	t.Helper()
	ctx := context.Background()

	if err := vols.Create(ctx, &notebook.NotebookVolume{ProjectID: projectID, ID: "vol-cols", Label: "cols", WorkDir: "/old", Status: notebook.VolumeStatusBound}); err != nil {
		t.Fatal(err)
	}
	if err := vols.SetStatus(ctx, projectID, "vol-cols", notebook.VolumeStatusReleased); err != nil {
		t.Fatal(err)
	}
	if err := vols.SetRuntimeID(ctx, projectID, "vol-cols", "rt-a"); err != nil {
		t.Fatalf("SetRuntimeID: %v", err)
	}
	if err := vols.SetWorkDir(ctx, projectID, "vol-cols", "/new"); err != nil {
		t.Fatalf("SetWorkDir: %v", err)
	}
	got, err := vols.Get(ctx, projectID, "vol-cols")
	if err != nil || got == nil {
		t.Fatalf("get: %+v, %v", got, err)
	}
	if got.Status != notebook.VolumeStatusReleased || got.RuntimeID != "rt-a" || got.WorkDir != "/new" || got.Label != "cols" {
		t.Fatalf("volume after column writes = %+v", got)
	}

	if err := vols.SetRuntimeID(ctx, projectID, "vol-missing", "rt-a"); !errors.Is(err, notebook.ErrNotFound) {
		t.Fatalf("SetRuntimeID on a missing row = %v, want ErrNotFound", err)
	}
	if err := vols.SetWorkDir(ctx, projectID, "vol-missing", "/x"); !errors.Is(err, notebook.ErrNotFound) {
		t.Fatalf("SetWorkDir on a missing row = %v, want ErrNotFound", err)
	}

	// Every lookup and write is scoped to the project: another project's
	// id reads as missing and its writes change nothing.
	const otherProject = "other-project"
	if got, err := vols.Get(ctx, otherProject, "vol-cols"); err != nil || got != nil {
		t.Fatalf("Get from another project = %+v, %v; want nil", got, err)
	}
	if err := vols.SetWorkDir(ctx, otherProject, "vol-cols", "/x"); !errors.Is(err, notebook.ErrNotFound) {
		t.Fatalf("SetWorkDir from another project = %v, want ErrNotFound", err)
	}
	if err := vols.SetStatus(ctx, otherProject, "vol-cols", notebook.VolumeStatusBound); err != nil {
		t.Fatal(err)
	}
	if err := vols.Delete(ctx, otherProject, "vol-cols"); err != nil {
		t.Fatal(err)
	}
	got, err = vols.Get(ctx, projectID, "vol-cols")
	if err != nil || got == nil || got.Status != notebook.VolumeStatusReleased || got.WorkDir != "/new" {
		t.Fatalf("volume after another project's writes = %+v, %v", got, err)
	}
}
