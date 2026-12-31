package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/pipeline/run"
	"github.com/loykin/piper/internal/workloadlog"
)

func logOf(lines ...string) run.StepLogFunc {
	return func(context.Context, *run.Step) (workloadlog.Read, bool, error) {
		return func(_ context.Context, _ string, _ bool, emit func(workloadlog.Line) error) error {
			for i, text := range lines {
				if err := emit(workloadlog.Line{Ts: time.Unix(int64(i), 0), Text: text}); err != nil {
					return err
				}
			}
			return nil
		}, true, nil
	}
}

func withStep(t *testing.T, d Deps) Deps {
	t.Helper()
	if err := d.Steps.Upsert(context.Background(), &run.Step{ProjectID: "a", RunID: "r1", StepName: "train", Status: run.StepFailed, Attempts: 2}); err != nil {
		t.Fatal(err)
	}
	return d
}

func numbers(lines []logLine) string {
	out := []string{}
	for _, l := range lines {
		out = append(out, fmt.Sprint(l.Line))
	}
	return strings.Join(out, " ")
}

func TestReadStepLog(t *testing.T) {
	d := withStep(t, newDeps(t))
	lines := make([]string, 1000)
	for i := range lines {
		lines[i] = fmt.Sprintf("epoch %d", i+1)
	}
	lines[9], lines[11], lines[899] = "Warning: small data", "WARNING: lr", "ValueError: nan"
	d.StepLog = logOf(lines...)
	read := func(args string) stepLog {
		t.Helper()
		got, err := call(t, d, "a", "piper_read_step_log", `{"run_id":"r1","step":"train"`+args+`}`)
		if err != nil {
			t.Fatalf("%s: %v", args, err)
		}
		var out stepLog
		if err := json.Unmarshal([]byte(got), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, tc := range []struct {
		args, lines string
		next        int
		matches     int
	}{
		{`,"max_lines":3`, "998 999 1000", 0, -1},
		{`,"start_line":1,"max_lines":2`, "1 2", 3, -1},
		{`,"start_line":999`, "999 1000", 0, -1},
		{`,"start_line":2000`, "", 0, -1},
		{`,"search":"warning|error"`, "10 12 900", 0, 3},
		{`,"search":"warning|error","max_lines":2`, "10 12", 900, 3},
		{`,"search":"warning|error","start_line":900`, "900", 0, 3},
		// Context lines come once, also where two matches share them.
		{`,"search":"warning|error","context":2,"max_lines":9`, "8 9 10 11 12 13 14", 900, 3},
		{`,"search":"warning","context":2,"max_lines":1`, "8 9 10", 12, 2},
		{`,"search":"no such"`, "", 0, 0},
	} {
		got := read(tc.args)
		matches := -1
		if got.Matches != nil {
			matches = *got.Matches
		}
		if numbers(got.Lines) != tc.lines || got.NextLine != tc.next || matches != tc.matches || got.TotalLines != 1000 {
			t.Errorf("%s = %q, next %d, matches %d, total %d", tc.args, numbers(got.Lines), got.NextLine, matches, got.TotalLines)
		}
	}
	if got := read(""); got.Attempt != 2 || got.Status != run.StepFailed || !got.Ended || got.LastLineAt == nil {
		t.Errorf("log = %+v", got)
	}

	// Every line is reached by reading on, however long the lines are.
	for i := range lines {
		lines[i] = strings.Repeat("x", 3000)
	}
	seen := 0
	for next := 1; next != 0; {
		got := read(fmt.Sprintf(`,"start_line":%d,"max_lines":2000`, next))
		size := 0
		for _, l := range got.Lines {
			size += len(l.Text)
		}
		if size > maxAnswerBytes || len(got.Lines) == 0 || got.Lines[0].Line != seen+1 {
			t.Fatalf("from %d: %d bytes, %d lines", next, size, len(got.Lines))
		}
		seen, next = seen+len(got.Lines), got.NextLine
	}
	if seen != 1000 {
		t.Errorf("read %d lines", seen)
	}

	d.StepLog = logOf(" 10%\r 55%\r100% done\r", "\x1b[31mred\x1b[0m", strings.Repeat("가", 2000))
	got := read("")
	if got.Lines[0].Text != "100% done" || got.Lines[1].Text != "red" || !strings.HasSuffix(got.Lines[2].Text, "… (1904 more bytes)") {
		t.Errorf("shown = %+v", got.Lines)
	}
}

type logHooks struct{ run.RunHooks }

func (logHooks) BeforeGetRun(context.Context, *http.Request, string) error { return nil }
func (logHooks) BeforeGetLogs(_ context.Context, _ *http.Request, _, step string) error {
	return errors.New("no logs of " + step)
}

func TestReadStepLogRefuses(t *testing.T) {
	d := withStep(t, newDeps(t))
	d.StepLog = logOf("x")
	check := func(project, args, want string) {
		t.Helper()
		if got, err := call(t, d, project, "piper_read_step_log", args); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %s, %v; want %q", args, got, err, want)
		}
	}
	check("b", `{"run_id":"r1","step":"train"}`, "not found")
	check("a", `{"run_id":"r1","step":"trian"}`, "its steps: train")
	check("a", `{"run_id":"r1"}`, "required")
	check("a", `{"run_id":"r1","step":"train","attempt":3}`, "2 attempt")
	check("a", `{"run_id":"r1","step":"train","search":"("}`, "search")
	check("a", `{"run_id":"r1","step":"train","max_lines":2001}`, "max_lines")
	d.StepLog = func(context.Context, *run.Step) (workloadlog.Read, bool, error) {
		return nil, false, errors.New("dial 10.0.0.1")
	}
	check("a", `{"run_id":"r1","step":"train"}`, "the server log says why")
	d.Hooks = logHooks{}
	check("a", `{"run_id":"r1","step":"train"}`, "no logs of train")
}

// files are a run's artifacts by "step/artifact/file".
type files map[string]string

func (f files) List(context.Context, string, string) ([]run.StepArtifacts, error) {
	var out []run.StepArtifacts
	for path, content := range f {
		p := strings.SplitN(path, "/", 3)
		out = append(out, run.StepArtifacts{Step: p[0], Artifacts: []run.ArtifactEntry{{Name: p[1], Files: []run.ArtifactFile{{Path: p[2], Size: int64(len(content))}}}}})
	}
	return out, nil
}

func (f files) Open(_ context.Context, _, _, step, rest string) (io.ReadCloser, int64, error) {
	content, ok := f[step+"/"+rest]
	if !ok {
		return nil, 0, run.ErrNotFound
	}
	return io.NopCloser(strings.NewReader(content)), int64(len(content)), nil
}

func (files) ServeDownload(http.ResponseWriter, *http.Request, string, string, string, string) {}

func TestReadsATable(t *testing.T) {
	d := newDeps(t)
	allowed := true
	d.ArtifactContents = func(context.Context, string) (bool, error) { return allowed, nil }
	d.Artifacts = files{
		"train/out/by.csv":  "class,day,count\na,2026-01-01,1\nb,2026-01-01,\na,2026-01-02,3\n",
		"train/out/bad.csv": "a,b\n1\n", "train/out/long.csv": "a,b\n" + strings.Repeat("1,"+strings.Repeat("x", 1000)+"\n", 200),
	}
	for args, want := range map[string]string{
		`"path":"train/out/by.csv","columns":["count","class"],"where":[{"column":"class","values":["a","c"]}],"limit":1`: `{"columns":[{"name":"count","type":"number"},{"name":"class","type":"text"}],"matching_rows":2,"next_offset":1,"offset":0,"rows":[[1,"a"]],"table_rows":3}`,
		`"path":"train/out/by.csv","columns":["day"],"where":[{"column":"count","values":[null,3]}],"offset":1`:           `{"columns":[{"name":"day","type":"time"}],"matching_rows":2,"offset":1,"rows":[["2026-01-02"]],"table_rows":3}`,
	} {
		if got, err := call(t, d, "a", "piper_read_run_table", `{"run_id":"r1",`+args+`}`); err != nil || got != want {
			t.Errorf("%s = %s, %v", args, got, err)
		}
	}
	if got, err := call(t, d, "a", "piper_read_run_table", `{"run_id":"r1","path":"train/out/long.csv"}`); err != nil || len(got) > maxAnswerBytes+1000 || !strings.Contains(got, `"next_offset":6`) {
		t.Errorf("long = %d bytes, %v", len(got), err)
	}
	for args, want := range map[string]string{
		`"path":"train/out/by.csv","columns":["klass"]`: `has ["class" "day" "count"]`,
		`"path":"train/out/bad.csv"`:                    "line 2",
		`"path":"train/out/none.csv"`:                   "no artifact file",
		`"path":"train/out/by.csv","limit":5000`:        "between 1 and 1000",
	} {
		if _, err := call(t, d, "a", "piper_read_run_table", `{"run_id":"r1",`+args+`}`); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %v; want %q", args, err, want)
		}
	}
	if _, err := call(t, d, "b", "piper_read_run_table", `{"run_id":"r1","path":"train/out/by.csv"}`); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("another project = %v", err)
	}
	allowed = false
	if _, err := call(t, d, "a", "piper_read_run_table", `{"run_id":"r1","path":"train/out/by.csv"}`); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Errorf("turned off = %v", err)
	}
}

// Deleted files are not files the run never wrote.
func TestReadsOfARunWithoutItsFiles(t *testing.T) {
	d := newDeps(t)
	d.ArtifactContents = func(context.Context, string) (bool, error) { return true, nil }
	d.Artifacts = files{}
	gone := time.Date(2027, 3, 3, 0, 0, 0, 0, time.UTC)
	d.Runs = goneFiles{d.Runs, gone}
	for tool, args := range map[string]string{
		"piper_list_run_artifacts": `{"run_id":"r1"}`,
		"piper_read_run_artifact":  `{"run_id":"r1","path":"train/out/a.txt"}`,
		"piper_read_run_table":     `{"run_id":"r1","path":"train/out/a.csv"}`,
		"piper_read_step_log":      `{"run_id":"r1","step":"train"}`,
	} {
		if _, err := call(t, d, "a", tool, args); err == nil || !strings.Contains(err.Error(), "deleted the files and logs of run \"r1\" on 2027-03-03") {
			t.Errorf("%s = %v", tool, err)
		}
	}
	if got, err := call(t, d, "a", "piper_get_run", `{"id":"r1"}`); err != nil || !strings.Contains(string(got), `"deletion":"files_done"`) {
		t.Errorf("piper_get_run = %s, %v", got, err)
	}
}

type goneFiles struct {
	run.Repository
	at time.Time
}

func (g goneFiles) Get(ctx context.Context, projectID, id string) (*run.Run, error) {
	r, err := g.Repository.Get(ctx, projectID, id)
	if r != nil {
		r.Deletion, r.FilesDeletedAt = run.DeletionFilesDone, &g.at
	}
	return r, err
}

func TestArtifacts(t *testing.T) {
	d := newDeps(t)
	allowed := true
	d.ArtifactContents = func(context.Context, string) (bool, error) { return allowed, nil }
	long := strings.Repeat("이름,값\n", 20000)
	notebook := `{"nbformat":4,"nbformat_minor":4,"metadata":{},"cells":[
	 {"cell_type":"markdown","metadata":{},"source":"# Loss"},
	 {"cell_type":"code","metadata":{},"source":["import x\n","x.plot()"],"execution_count":1,"outputs":[
	  {"output_type":"stream","name":"stdout","text":["fit\n"]},
	  {"output_type":"stream","name":"stdout","text":"\r 50%"},{"output_type":"stream","name":"stdout","text":"\rdone\n"},
	  {"output_type":"display_data","metadata":{},"data":{"image/png":"aGVsbG8=","text/plain":"<Figure>"}},
	  {"output_type":"execute_result","execution_count":1,"metadata":{},"data":{"text/html":"<table>","text/plain":["   lr\n","0  1"]}},
	  {"output_type":"display_data","metadata":{},"data":{"image/svg+xml":"<svg>"}},
	  {"output_type":"error","ename":"ValueError","evalue":"nan","traceback":["\u001b[0;31mValueError\u001b[0m: nan"]}]}]}`
	d.Artifacts = files{
		"train/out/metrics.json": `{"acc":0.9}`, "train/out/long.csv": long, "train/model/w.bin": "\x00\x01\x02",
		"train/out/run.ipynb": notebook, "train/out/broken.ipynb": "{", "eval/out/empty.txt": "",
	}
	read := func(args string) artifactText {
		t.Helper()
		got, err := call(t, d, "a", "piper_read_run_artifact", `{"run_id":"r1",`+args+`}`)
		if err != nil {
			t.Fatalf("%s: %v", args, err)
		}
		var out artifactText
		if err := json.Unmarshal([]byte(got), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	got, err := call(t, d, "a", "piper_list_run_artifacts", `{"run_id":"r1","step":"train","limit":2,"offset":1}`)
	if err != nil || !strings.Contains(got, `"total":5`) || strings.Index(got, "broken.ipynb") > strings.Index(got, "long.csv") || strings.Contains(got, "w.bin") {
		t.Errorf("list = %s, %v", got, err)
	}
	if got := read(`"path":"train/out/metrics.json"`); got.Text != `{"acc":0.9}` || got.Format != "text" || got.NextOffset != 0 {
		t.Errorf("json = %+v", got)
	}
	if got := read(`"path":"train/model/w.bin"`); got.Text != "" || got.Format != "binary" || got.Size != 3 {
		t.Errorf("binary = %+v", got)
	}
	if got := read(`"path":"eval/out/empty.txt"`); got.Text != "" || got.Format != "text" {
		t.Errorf("empty = %+v", got)
	}
	if got := read(`"path":"train/out/broken.ipynb"`); got.Text != "{" || got.Format != "text" {
		t.Errorf("broken notebook = %+v", got)
	}

	// The parts of a long file are the file, never half a character.
	for _, size := range []int{maxAnswerBytes, 1000, 4} {
		var all bytes.Buffer
		for next, parts := int64(0), 0; ; parts++ {
			got := read(fmt.Sprintf(`"path":"train/out/long.csv","offset":%d,"max_bytes":%d`, next, size))
			all.WriteString(got.Text)
			if next = got.NextOffset; next == 0 || parts > 50 {
				break
			}
		}
		if !strings.HasPrefix(long, all.String()) || size == maxAnswerBytes && all.Len() != len(long) {
			t.Errorf("parts of %d: %d bytes of %d", size, all.Len(), len(long))
		}
	}
	if got := read(`"path":"train/out/long.csv","offset":1,"max_bytes":20`); got.Format != "text" {
		t.Errorf("from inside a character = %+v", got)
	}

	nb := read(`"path":"train/out/run.ipynb"`)
	const want = `## cell 0 (markdown)
# Loss

## cell 1 (code)
import x
x.plot()
--- stdout
fit
done
--- output
<Figure>
[image/png not shown]
--- output
   lr
0  1
--- output
[image/svg+xml not shown]
--- error: ValueError: nan
ValueError: nan

`
	if nb.Format != "notebook" || nb.Text != want {
		t.Errorf("notebook = %s %s", nb.Format, nb.Text)
	}

	for args, want := range map[string]string{
		`"path":"train/out/none"`:                       "no artifact file",
		`"path":"train"`:                                "required",
		`"path":"train/out/metrics.json","offset":99`:   "past the end",
		`"path":"train/out/metrics.json","max_bytes":1`: "max_bytes",
	} {
		if got, err := call(t, d, "a", "piper_read_run_artifact", `{"run_id":"r1",`+args+`}`); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %s, %v", args, got, err)
		}
	}
	if _, err := call(t, d, "b", "piper_read_run_artifact", `{"run_id":"r1","path":"train/out/metrics.json"}`); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("another project = %v", err)
	}
	allowed = false
	if _, err := call(t, d, "a", "piper_read_run_artifact", `{"run_id":"r1","path":"train/out/metrics.json"}`); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Errorf("turned off = %v", err)
	}
	if _, err := call(t, d, "a", "piper_list_run_artifacts", `{"run_id":"r1"}`); err != nil {
		t.Errorf("the list with contents off = %v", err)
	}
}
