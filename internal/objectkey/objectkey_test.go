package objectkey

import "testing"

func TestUpload(t *testing.T) {
	if got := Upload("p1", "u1"); got != "projects/p1/uploads/u1/" {
		t.Fatalf("Upload = %q", got)
	}
	if got := Project("p1"); got != "projects/p1/" {
		t.Fatalf("Project = %q", got)
	}
}

func TestUploadPanicsOnBadSegment(t *testing.T) {
	for _, bad := range [][2]string{{"", "u"}, {"p", ""}, {"p/x", "u"}, {"p", ".."}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Upload(%q, %q) did not panic", bad[0], bad[1])
				}
			}()
			Upload(bad[0], bad[1])
		}()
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
