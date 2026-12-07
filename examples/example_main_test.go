//go:build example_e2e

package examples

import (
	"context"
	"flag"
	"os"
	"testing"

	agentpkg "github.com/loykin/piper/internal/pipeline/worker/agent"
)

// TestMain intercepts subprocess invocations from the baremetal driver.
// When the driver spawns "<test-binary> agent exec --task-file=...", os.Args[1] is "agent".
// In normal test runs, os.Args[1] is always a -test.* flag, so there is no conflict.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "agent" && os.Args[2] == "exec" {
		os.Exit(runAgentExecInExamples())
	}
	os.Exit(m.Run())
}

func runAgentExecInExamples() int {
	var (
		taskFile   string
		outputDir  string
		inputDir   string
		resultFile string
	)
	fs := flag.NewFlagSet("agent exec", flag.ContinueOnError)
	fs.StringVar(&taskFile, "task-file", "", "")
	fs.StringVar(&outputDir, "output-dir", "", "")
	fs.StringVar(&inputDir, "input-dir", "", "")
	fs.StringVar(&resultFile, "result-file", "", "")

	args := os.Args[1:]
	for i, a := range args {
		if a == "exec" {
			args = args[i+1:]
			break
		}
	}
	_ = fs.Parse(args)

	if len(fs.Args()) != 0 {
		return 1
	}
	task, err := agentpkg.DecodeTaskFile(taskFile)
	if err != nil {
		return 1
	}

	r, err := agentpkg.New(agentpkg.Config{
		Access:    task.Access,
		OutputDir: outputDir,
		InputDir:  inputDir,
	})
	if err != nil {
		return 1
	}

	result := r.Run(context.Background(), task)

	if err := agentpkg.DeliverResult(result, resultFile); err != nil {
		return 1
	}
	return 0
}
