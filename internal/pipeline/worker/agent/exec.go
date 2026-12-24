// Package taskruntime provides the RuntimeDriver interface and shared
// utilities for executing pipeline steps across different environments.
package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/loykin/piper/internal/proto"
)

// AgentExecConfig holds the parameters needed to build a piper agent exec
// argument list. It is environment-agnostic; each RuntimeDriver supplies
// the paths it mounts or creates.
//
// It carries no store URL or token: those travel only in the task file
// (task.Access), never on argv.
type AgentExecConfig struct {
	OutputDir string
	InputDir  string
	// TaskFile is the environment-side path to the proto.Task JSON file the
	// driver wrote (WriteTaskFile) or mounted. The task travels only as a
	// file, so secret-bearing task env never appears in argv.
	TaskFile string
	// ResultFile is the path inside the execution environment where the agent
	// writes the AgentResult JSON.
	ResultFile string
	// LogFile is where the agent writes the step's output instead of its own
	// stdout and stderr. Only the baremetal driver sets it.
	LogFile string
}

// BuildAgentExec returns the argv slice for `piper agent exec`, not including
// the binary itself.
func BuildAgentExec(cfg AgentExecConfig) ([]string, error) {
	if cfg.ResultFile == "" {
		return nil, fmt.Errorf("agent.BuildAgentExec: ResultFile is required")
	}
	if cfg.TaskFile == "" {
		return nil, fmt.Errorf("agent.BuildAgentExec: TaskFile is required")
	}

	args := []string{
		"agent", "exec",
		"--result-file=" + cfg.ResultFile,
		"--task-file=" + cfg.TaskFile,
	}
	if cfg.OutputDir != "" {
		args = append(args, "--output-dir="+cfg.OutputDir)
	}
	if cfg.InputDir != "" {
		args = append(args, "--input-dir="+cfg.InputDir)
	}
	if cfg.LogFile != "" {
		args = append(args, "--log-file="+cfg.LogFile)
	}
	return args, nil
}

// WriteTaskFile writes a proto.Task JSON payload for piper agent exec.
func WriteTaskFile(path string, task *proto.Task) error {
	if path == "" {
		return fmt.Errorf("task file path is required")
	}
	data, err := json.Marshal(task)
	if err != nil {
		return fmt.Errorf("marshal task: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("create task file dir: %w", err)
	}
	return os.WriteFile(path, data, 0600)
}

// DecodeTaskFile reads a proto.Task JSON payload written by WriteTaskFile.
func DecodeTaskFile(path string) (*proto.Task, error) {
	if path == "" {
		return nil, fmt.Errorf("task file path is required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read task file: %w", err)
	}
	var task proto.Task
	if err := json.Unmarshal(data, &task); err != nil {
		return nil, fmt.Errorf("decode task file: %w", err)
	}
	return &task, nil
}

// AgentResult is the JSON written to --result-file by piper agent exec.
type AgentResult struct {
	Version int              `json:"version"`
	Result  proto.TaskResult `json:"result"`
}

const agentResultVersion = 1

const terminationLog = "/dev/termination-log"

// WriteAgentResult serializes result to JSON for use in AgentResult files.
func WriteAgentResult(result proto.TaskResult) ([]byte, error) {
	ar := AgentResult{Version: agentResultVersion, Result: result}
	return json.Marshal(ar)
}

// ReadAgentResult decodes an AgentResult from raw JSON bytes.
func ReadAgentResult(data []byte) (proto.TaskResult, error) {
	var ar AgentResult
	if err := json.Unmarshal(data, &ar); err != nil {
		return proto.TaskResult{}, fmt.Errorf("decode agent result: %w", err)
	}
	return ar.Result, nil
}

// DeliverResult writes a TaskResult for the parent worker to forward.
func DeliverResult(result proto.TaskResult, resultFile string) error {
	if resultFile == "" {
		return fmt.Errorf("result file path is required")
	}
	return WriteResultFile(resultFile, result)
}

// WriteResultFile atomically writes an AgentResult JSON to path.
// On k8s path is the termination log: a device, so it is not renamed into
// place, and limited in size, so the result is cut to fit.
func WriteResultFile(path string, result proto.TaskResult) error {
	if path == terminationLog {
		result = truncateForTerminationLog(result)
	}
	data, err := WriteAgentResult(result)
	if err != nil {
		return err
	}
	if path == terminationLog {
		return writeFile(path, data)
	}
	return writeFileAtomic(path, data)
}

func writeFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0644)
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".result-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp result file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, path)
}

// truncateForTerminationLog trims an AgentResult JSON to fit within
// Kubernetes termination message limit (4096 bytes).
func truncateForTerminationLog(result proto.TaskResult) proto.TaskResult {
	const (
		maxError  = 2048
		softLimit = 3584
		hardLimit = 4096
	)
	if len(result.Error) > maxError {
		result.Error = result.Error[:maxError] + "... [truncated]"
	}
	data, err := json.Marshal(AgentResult{Version: agentResultVersion, Result: result})
	if err != nil || len(data) <= softLimit {
		return result
	}
	// Shrink error further until it fits.
	for len(result.Error) > 0 && len(data) > softLimit {
		cut := len(result.Error) / 2
		if cut == 0 {
			break
		}
		result.Error = result.Error[:cut] + "... [truncated]"
		data, err = json.Marshal(AgentResult{Version: agentResultVersion, Result: result})
		if err != nil {
			break
		}
	}
	if len(data) > softLimit && len(result.Metrics) > 0 {
		metrics := make(map[string]float64, len(result.Metrics))
		keys := make([]string, 0, len(result.Metrics))
		for key, value := range result.Metrics {
			metrics[key] = value
			keys = append(keys, key)
		}
		result.Metrics = metrics
		sort.Strings(keys)
		for i := len(keys) - 1; i >= 0 && len(data) > softLimit; i-- {
			delete(result.Metrics, keys[i])
			data, err = json.Marshal(AgentResult{Version: agentResultVersion, Result: result})
			if err != nil {
				break
			}
		}
	}
	if len(data) > hardLimit {
		result.Error = "task failed; detail exceeded termination message limit"
	}
	return result
}
