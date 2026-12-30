package agent

import (
	"strings"
	"testing"

	"github.com/loykin/piper/internal/proto"
)

func TestBuildAgentExecRequiresResultAndTaskFile(t *testing.T) {
	for _, tc := range []struct {
		cfg  AgentExecConfig
		want string
	}{
		{AgentExecConfig{TaskFile: "/run/piper/task.json"}, "ResultFile is required"},
		{AgentExecConfig{ResultFile: "/tmp/result.json"}, "TaskFile is required"},
	} {
		if _, err := BuildAgentExec(tc.cfg); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("BuildAgentExec(%+v) error = %v, want %q", tc.cfg, err, tc.want)
		}
	}
}

func TestBuildAgentExecPassesTheTaskOnlyAsAFile(t *testing.T) {
	args, err := BuildAgentExec(AgentExecConfig{TaskFile: "/run/piper/task.json", ResultFile: "/tmp/result.json"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--task-file=/run/piper/task.json") {
		t.Fatalf("child args missing task file: %s", joined)
	}
	for _, flag := range []string{"--task=", "--master", "--worker-token", "--report-mode", "--git-user", "--git-token"} {
		if strings.Contains(joined, flag) {
			t.Fatalf("child args contain %s: %s", flag, joined)
		}
	}
}

func TestBuildAgentExecPreparedRoot(t *testing.T) {
	cfg := AgentExecConfig{TaskFile: "/t.json", ResultFile: "/r.json"}
	for root, want := range map[string]bool{"": false, "/data/prepared": true} {
		cfg.PreparedRoot = root
		args, err := BuildAgentExec(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(strings.Join(args, " "), "--prepared-root"); got != want {
			t.Errorf("%q: args = %v", root, args)
		}
	}
}

func TestTruncateForTerminationLogStaysReadable(t *testing.T) {
	data, err := WriteAgentResult(truncateForTerminationLog(proto.TaskResult{TaskID: "r:s", Error: "boom " + strings.Repeat("\"\n", 5000)}))
	if err != nil || len(data) > 4096 {
		t.Fatalf("len = %d, err = %v", len(data), err)
	}
	if got, err := ReadAgentResult(data); err != nil || got.TaskID != "r:s" || !strings.HasPrefix(got.Error, "boom ") {
		t.Fatalf("result = %+v, %v", got, err)
	}
}
