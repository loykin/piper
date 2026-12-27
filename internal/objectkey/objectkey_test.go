package objectkey

import (
	"path/filepath"
	"testing"
)

func TestConstructors(t *testing.T) {
	cases := map[string][2]string{
		"Project":  {Project("p1"), "projects/p1/"},
		"Run":      {Run("p1", "r1"), "projects/p1/runs/r1/"},
		"Artifact": {Artifact("p1", "r1", "train", "model"), "projects/p1/runs/r1/train/model"},
		"StepLog":  {StepLog("p1", "r1", "train", 2), "projects/p1/runs/r1/train.2.log"},
		"Snapshot": {Snapshot("p1", "s1"), "projects/p1/snapshots/s1/"},
		"Upload":   {Upload("p1", "u1"), "projects/p1/uploads/u1/"},
	}
	for name, c := range cases {
		if c[0] != c[1] {
			t.Errorf("%s = %q, want %q", name, c[0], c[1])
		}
	}
}

func mustPanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s did not panic", name)
		}
	}()
	f()
}

func TestConstructorsPanicOnBadSegment(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "a/b", `a\b`} {
		mustPanic(t, "Project("+bad+")", func() { Project(bad) })
		mustPanic(t, "Run run="+bad, func() { Run("p", bad) })
		mustPanic(t, "Run project="+bad, func() { Run(bad, "r") })
		mustPanic(t, "Artifact step="+bad, func() { Artifact("p", "r", bad, "a") })
		mustPanic(t, "Artifact artifact="+bad, func() { Artifact("p", "r", "s", bad) })
		mustPanic(t, "Artifact run="+bad, func() { Artifact("p", bad, "s", "a") })
		mustPanic(t, "Snapshot id="+bad, func() { Snapshot("p", bad) })
		mustPanic(t, "Upload id="+bad, func() { Upload("p", bad) })
	}
}

func TestCheckSegment(t *testing.T) {
	if err := CheckSegment("run-1"); err != nil {
		t.Fatalf("CheckSegment(run-1) = %v", err)
	}
	for _, bad := range []string{"", ".", "..", "a/b", `a\b`} {
		if CheckSegment(bad) == nil {
			t.Errorf("CheckSegment(%q) = nil, want an error", bad)
		}
	}
}

func TestProjectOf(t *testing.T) {
	ok := map[string]string{
		"projects/p1/":                      "p1",
		"projects/p1/runs/r1/s/a/file.bin":  "p1",
		"projects/p2/snapshots/s1/main.py":  "p2",
		"projects/p3/uploads/u1/":           "p3",
		"projects/p4/runs/r1/train/model":   "p4",
		"projects/p5/runs/r1/train/model/x": "p5",
	}
	for key, want := range ok {
		got, fine := ProjectOf(key)
		if !fine || got != want {
			t.Errorf("ProjectOf(%q) = %q, %v; want %q", key, got, fine, want)
		}
	}
	for _, bad := range []string{
		"",
		"projects/",
		"projects",
		"/projects/p1/x",
		"runs/r1/x",
		"projects/../p1/x",
		"projects/p1/../p2/x",
		"projects/p1/runs/r1/..",
		"projects//x",
		"projects/p1//x",
		"projects/./x",
		"other/projects/p1/x",
	} {
		if got, fine := ProjectOf(bad); fine {
			t.Errorf("ProjectOf(%q) = %q, true; want rejection", bad, got)
		}
	}
}

func TestLocalPath(t *testing.T) {
	root := filepath.Join("data", "work")
	got := LocalPath(root, Run("p1", "r1")+"train")
	want := filepath.Join("data", "work", "projects", "p1", "runs", "r1", "train")
	if got != want {
		t.Fatalf("LocalPath = %q, want %q", got, want)
	}
}

func TestCleanUploadPath(t *testing.T) {
	ok := map[string]string{
		"model.bin":           "model.bin",
		"/weights/a.bin":      "weights/a.bin",
		"dir\\sub\\file.txt":  "dir/sub/file.txt",
		"./a//b/./c":          "a/b/c",
		"  spaced/name.txt  ": "spaced/name.txt",
	}
	for in, want := range ok {
		got, err := CleanUploadPath(in)
		if err != nil || got != want {
			t.Errorf("CleanUploadPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "  ", "/", ".", "../x", "a/../../x", "a/..", "a\\..\\b"} {
		if got, err := CleanUploadPath(bad); err == nil {
			t.Errorf("CleanUploadPath(%q) = %q, want an error", bad, got)
		}
	}
}

func TestLocalRoots(t *testing.T) {
	if got, want := WorkRoot("/o"), filepath.Join("/o", "work"); got != want {
		t.Errorf("WorkRoot = %q, want %q", got, want)
	}
	if got, want := CacheRoot("/o"), filepath.Join("/o", "cache"); got != want {
		t.Errorf("CacheRoot = %q, want %q", got, want)
	}
	if got, want := StepWorkspace("/o/work", "p", "r", "s"), filepath.Join("/o/work", "projects", "p", "runs", "r", "s"); got != want {
		t.Errorf("StepWorkspace = %q, want %q", got, want)
	}
	mustPanic(t, "StepWorkspace step=..", func() { StepWorkspace("/o", "p", "r", "..") })
}

func TestFileAndSplitFile(t *testing.T) {
	if key, err := File("p", "runs/r1/train/model/"); err != nil || key != "projects/p/runs/r1/train/model/" {
		t.Fatalf("File = %q, %v", key, err)
	}
	for _, rel := range []string{"", "/", "/runs", "runs//x", "../q", "runs/../../q", "runs/."} {
		if key, err := File("p", rel); err == nil {
			t.Errorf("File(%q) = %q, want an error", rel, key)
		}
	}
	for rel, want := range map[string][3]string{
		"runs":                 {"runs", "", ""},
		"runs/r1/":             {"runs", "r1", ""},
		"runs/r1/train/model/": {"runs", "r1", "train/model"},
	} {
		folder, id, rest := SplitFile(rel)
		if got := [3]string{folder, id, rest}; got != want {
			t.Errorf("SplitFile(%q) = %v, want %v", rel, got, want)
		}
	}
}
