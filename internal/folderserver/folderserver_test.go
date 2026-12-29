package folderserver

import (
	"os/exec"
	"slices"
	"testing"
)

// $NAME is replaced in the arguments, so one manifest works on every runtime. Without
// prepare no shell is needed, which an image may not have.
func TestArgvExpandsItsArguments(t *testing.T) {
	spec := Spec{Command: []string{"$PIPER_MODEL_DIR/serve", "${PIPER_MODEL_DIR}", "$(PIPER_SERVICE_NAME)", "$OTHER"}}
	got := spec.Argv(map[string]string{"PIPER_MODEL_DIR": "/piper/model", "PIPER_SERVICE_NAME": "demo"})
	if want := []string{"/piper/model/serve", "/piper/model", "demo", "$OTHER"}; !slices.Equal(got, want) {
		t.Fatalf("argv = %q, want %q", got, want)
	}
}

func TestArgvRunsPrepareFirst(t *testing.T) {
	spec := Spec{Prepare: [][]string{{"echo", "for $NAME"}}, Command: []string{"echo", "serve $NAME"}}
	argv := spec.Argv(map[string]string{"NAME": "it's $(me)"})
	out, err := exec.CommandContext(t.Context(), argv[0], argv[1:]...).Output()
	if want := "for it's $(me)\nserve it's $(me)\n"; err != nil || string(out) != want {
		t.Fatalf("got %q, %v; want %q", out, err, want)
	}
}
