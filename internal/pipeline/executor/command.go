package executor

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/redact"
	"github.com/loykin/piper/internal/srcfetch"
	"gopkg.in/yaml.v3"
)

type CommandExecutor struct{}

func (e *CommandExecutor) Execute(ctx context.Context, step *pipeline.Step, cfg ExecConfig) (string, error) {
	if len(step.Run.Command) == 0 {
		return "", fmt.Errorf("step %q: command is empty", step.Name)
	}

	workDir := cfg.WorkDir
	scriptPath := ""

	// A git step, or a local step with a path (its run's template snapshot),
	// is fetched and run from fetchDir. The command's actual cwd — and
	// therefore where any relative-path output it writes (.metrics.json,
	// outputs: artifacts) ends up — moves to fetchDir along with it. Callers
	// must read those outputs back from the same workDir this function
	// returns, not from cfg.OutputDir.
	if step.Run.Source == "git" || step.Run.UsesSnapshot() {
		fetcher, err := srcfetch.New(step.Run, cfg.SourceCfg)
		if err != nil {
			return "", err
		}
		fetchDir := cfg.fetchDir(step.Run)
		fetched, err := fetcher.Fetch(ctx, step.Run, fetchDir)
		if err != nil {
			return "", fmt.Errorf("fetch failed: %w", err)
		}
		if scriptPath, err = filepath.Abs(fetched); err != nil {
			return "", fmt.Errorf("resolve source path: %w", err)
		}
		if workDir, err = filepath.Abs(fetchDir); err != nil {
			return "", fmt.Errorf("resolve source work dir: %w", err)
		}
	}

	params := wholeNumbers(cfg.Params).(map[string]any)
	paramsFile, err := writeParamsFile(cfg.OutputDir, params)
	if err != nil {
		return "", err
	}

	// prepare and command share one environment, so anything a template
	// needs (script path, params) is available to both.
	env := cfg.Environ(step.Options.Env)
	env = setEnv(env, "PIPER_PARAMS_FILE="+paramsFile)
	if scriptPath != "" {
		env = setEnv(env, "PIPER_SCRIPT_PATH="+scriptPath)
	}
	for k, v := range params {
		env = setEnv(env, fmt.Sprintf("PIPER_PARAM_%s=%v", k, v))
	}

	slog.Info("running command", "step", step.Name, "cmd", redactArgs(step.Run.Command), "workDir", workDir)

	stdout, stderr := cfg.Stdout, cfg.Stderr
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}

	if err := runPrepare(ctx, step, env, workDir, stdout, stderr); err != nil {
		return "", err
	}

	cmd := exec.Command(step.Run.Command[0], step.Run.Command[1:]...)
	cmd.Dir = workDir
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Env = env
	// The command stays in the agent's process group, so a stop reaches it.
	return workDir, cmd.Run()
}

func redactArgs(args []string) []string {
	out := make([]string, len(args))
	for i, arg := range args {
		out[i] = redact.String(arg)
	}
	return out
}

// wholeNumbers returns a parameter value with its whole numbers as integers.
// Parameters reach the step through JSON, which reads every number as a
// float64, and Go prints one million of those as 1e+06.
func wholeNumbers(value any) any {
	switch v := value.(type) {
	case float64:
		// Up to 2^53 a float64 holds every integer exactly.
		if v == math.Trunc(v) && math.Abs(v) <= 1<<53 {
			return int64(v)
		}
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = wholeNumbers(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = wholeNumbers(item)
		}
		return out
	}
	return value
}

// writeParamsFile writes the step's parameters as YAML (types preserved) to
// a file the step reads through $PIPER_PARAMS_FILE — e.g. papermill -f.
func writeParamsFile(outputDir string, params map[string]any) (string, error) {
	data, err := yaml.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("marshal params: %w", err)
	}
	dir, err := filepath.Abs(outputDir)
	if err != nil {
		return "", fmt.Errorf("resolve params dir: %w", err)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("create params dir: %w", err)
	}
	path := filepath.Join(dir, ".piper-params.yaml")
	if err := os.WriteFile(path, data, 0644); err != nil {
		return "", fmt.Errorf("write params file: %w", err)
	}
	return path, nil
}
