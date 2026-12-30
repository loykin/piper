package executor

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/prepared"
)

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

// The key follows what the prepare commands name, and nothing else.
func TestPrepareKey(t *testing.T) {
	type world struct {
		lines []string
		files map[string]string
		env   []string
		opts  []manifest.EnvVar
	}
	bin := t.TempDir()
	write(t, bin, "python9", "1")
	base := func() world {
		return world{
			lines: []string{`python9 -m venv "$PIPER_PREPARED_DIR/venv"`, `pip install -r requirements.txt`},
			files: map[string]string{"requirements.txt": "-r more/base.txt\nnumpy", "more/base.txt": "scipy", "train.py": "1"},
			env:   []string{"PATH=" + bin, "PIPER_PARAM_lr=1", "PIPER_PREPARED_DIR=/x"},
		}
	}
	key := func(w world) string {
		t.Helper()
		dir := t.TempDir() // every run has another work directory
		for name, text := range w.files {
			write(t, dir, name, text)
		}
		step := &pipeline.Step{}
		step.Options.Env = w.opts
		for _, line := range w.lines {
			step.Run.Prepare = append(step.Run.Prepare, []string{"sh", "-c", line})
		}
		k, err := prepareKey(step, w.env, dir)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	first := key(base())
	for name, change := range map[string]func(*world){
		"nothing":              func(*world) {},
		"a parameter":          func(w *world) { w.env[1] = "PIPER_PARAM_lr=2" },
		"the code":             func(w *world) { w.files["train.py"] = "2" },
		"where it is prepared": func(w *world) { w.env[2] = "PIPER_PREPARED_DIR=/y" },
	} {
		w := base()
		change(&w)
		if key(w) != first {
			t.Errorf("changing %s made another key", name)
		}
	}
	for name, change := range map[string]func(*world){
		"a line":              func(w *world) { w.lines[1] += " -U" },
		"the file":            func(w *world) { w.files["requirements.txt"] += "\npandas" },
		"a file it names":     func(w *world) { w.files["more/base.txt"] = "scipy==1" },
		"an attached option":  func(w *world) { w.lines[1] = "pip install -rrequirements.txt" },
		"a named parameter":   func(w *world) { w.lines[1] += " torch==${PIPER_PARAM_lr}" },
		"the step's env":      func(w *world) { w.opts = []manifest.EnvVar{{Name: "PIP_INDEX_URL", Value: "x"}} },
		"a directory it uses": func(w *world) { w.lines[1] = "pip install ." },
	} {
		w := base()
		change(&w)
		if key(w) == first {
			t.Errorf("changing %s kept the key", name)
		}
	}
	for name, line := range map[string]string{"attached": "pip install -rrequirements.txt", "directory": "pip install ."} {
		w := base()
		w.lines[1] = line
		before := key(w)
		w.files["requirements.txt"] += "\npandas"
		if key(w) == before {
			t.Errorf("%s: a changed file kept the key", name)
		}
	}
	w := base()
	w.lines[1] = "pip install torch==$PIPER_PARAM_lr"
	before := key(w)
	w.env[1] = "PIPER_PARAM_lr=2"
	if key(w) == before {
		t.Error("another value of a named parameter kept the key")
	}
	write(t, bin, "python9", "22")
	if key(base()) == first {
		t.Error("another python kept the key")
	}
}

func TestReusePrepareRunsPrepareOnce(t *testing.T) {
	root, count := t.TempDir(), filepath.Join(t.TempDir(), "count")
	t.Setenv("PREPARE_COUNT", count) // a file the commands name would be part of the key
	step := &pipeline.Step{Name: "s", Run: pipeline.Run{
		ReusePrepare: true,
		Prepare:      [][]string{{"sh", "-c", `echo made >> "$PREPARE_COUNT"; echo tool > "$PIPER_PREPARED_DIR/tool"`}},
		Command:      []string{"sh", "-c", `cat "$PIPER_PREPARED_DIR/tool"`},
	}}
	run := func(keep bool) string {
		t.Helper()
		var out bytes.Buffer
		cfg := ExecConfig{WorkDir: t.TempDir(), OutputDir: t.TempDir(), Stdout: &out, Stderr: &out}
		if keep {
			cfg.PreparedDir = func(key string) string { return prepared.Path(root, "p", key) }
		}
		if _, err := New(step).Execute(t.Context(), step, cfg); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	made := func() int { b, _ := os.ReadFile(count); return strings.Count(string(b), "made") }
	for range 3 {
		if out := run(true); out != "tool\n" {
			t.Errorf("output = %q", out)
		}
	}
	if made() != 1 {
		t.Errorf("prepared %d times on a host that keeps it", made())
	}
	// A container keeps nothing: the same step prepares every time.
	for range 2 {
		run(false)
	}
	if made() != 3 {
		t.Errorf("prepared %d times in all, want 3", made())
	}
}
