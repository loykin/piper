//go:build e2e

package app

import (
	"context"
	"flag"
	"fmt"
	"os"
	"testing"

	pdriver "github.com/loykin/piper/pkg/pipeline/pipelinedriver"
	agentpkg "github.com/loykin/piper/pkg/pipeline/worker/agent"
)

// TestMain intercepts subprocess invocations from the baremetal driver.
// When the driver spawns "piper agent exec --task-file=...", os.Args[1] is "agent".
// In normal test runs, os.Args[1] is always a -test.* flag, so there is no
// conflict. No production code changes are needed.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "agent" && os.Args[2] == "exec" {
		os.Exit(runAgentExec())
	}
	os.Exit(m.Run())
}

// runAgentExec is a minimal "piper agent exec" handler for e2e tests.
// It avoids importing cmd/piper/commands (which would create an import cycle
// with this package, which cmd/piper imports through the root package).
func runAgentExec() int {
	var (
		taskB64    string
		taskFile   string
		outputDir  string
		inputDir   string
		storageURL string
		resultFile string
	)
	fs := flag.NewFlagSet("agent exec", flag.ContinueOnError)
	fs.StringVar(&taskB64, "task", "", "")
	fs.StringVar(&taskFile, "task-file", "", "")
	fs.StringVar(&outputDir, "output-dir", "./piper-outputs", "")
	fs.StringVar(&inputDir, "input-dir", "", "")
	fs.StringVar(&storageURL, "storage-url", "", "")
	fs.StringVar(&resultFile, "result-file", "", "")

	// Strip "agent" and "exec" prefix from os.Args.
	args := os.Args[1:]
	for i, a := range args {
		if a == "exec" {
			args = args[i+1:]
			break
		}
	}
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "agent exec parse flags: %v\n", err)
		return 1
	}

	if len(fs.Args()) != 0 {
		fmt.Fprintf(os.Stderr, "agent exec unexpected args: %v\n", fs.Args())
		return 1
	}
	task, err := agentpkg.DecodeTask(taskB64)
	if taskFile != "" {
		task, err = agentpkg.DecodeTaskFile(taskFile)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "agent exec decode task: %v\n", err)
		return 1
	}

	r, err := agentpkg.New(agentpkg.Config{
		OutputDir:  outputDir,
		InputDir:   inputDir,
		StorageURL: storageURL,
		GitUser:    pdriver.EnvValue(task.Env, "PIPER_GIT_USER"),
		GitToken:   pdriver.EnvValue(task.Env, "PIPER_GIT_TOKEN"),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "agent exec runner init: %v\n", err)
		return 1
	}

	result := r.Run(context.Background(), task)

	if err := agentpkg.DeliverResult(result, resultFile); err != nil {
		fmt.Fprintf(os.Stderr, "agent exec deliver result: %v\n", err)
		return 1
	}
	return 0
}
