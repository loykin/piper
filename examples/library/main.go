// Library mode example — in-process execution
//
// Embeds piper as a library to run pipelines directly.
// Runs in a single process with no server or worker required.
//
//	go run ./examples/library
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	piper "github.com/loykin/piper"
)

const pipelineYAML = `
apiVersion: piper/v1
kind: Pipeline

metadata:
  name: data-pipeline

spec:
  steps:
  - name: extract
    run:
      command: ["sh", "-c", "echo 'extracting data...' && echo 'row1,row2,row3' > $PIPER_OUTPUT_DIR/data.csv"]
    outputs:
      - name: data
        path: data.csv

  - name: transform
    run:
      command: ["sh", "-c", "echo 'transforming...' && tr ',' '\\n' < $PIPER_INPUT_DIR/data/data.csv > $PIPER_OUTPUT_DIR/rows.txt"]
    depends_on: [extract]
    inputs:
      - name: data
        from: extract/data
    outputs:
      - name: rows
        path: rows.txt

  - name: load
    run:
      command: ["sh", "-c", "echo 'loading...' && wc -l $PIPER_INPUT_DIR/rows/rows.txt"]
    depends_on: [transform]
    inputs:
      - name: rows
        from: transform/rows
`

func main() {
	p, err := piper.New(piper.Config{
		Auth:      piper.AuthConfig{Trusted: true},
		DB:        piper.DBConfig{Control: piper.DatabaseConfig{Path: ":memory:"}, Execution: piper.DatabaseConfig{Path: ":memory:"}},
		OutputDir: os.TempDir() + "/piper-example-library",
		Server:    piper.ServerConfig{AllowInsecureDevKey: true},
		Runtime: piper.RuntimeConfig{
			Type:      piper.RuntimeBaremetal,
			Baremetal: piper.BaremetalRuntimeConfig{MetaDir: os.TempDir() + "/piper-example-library-meta"},
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = p.Close() }()

	result, err := p.Run(context.Background(), []byte(pipelineYAML))
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("pipeline finished: failed=%v\n", result.Failed())
	for name, s := range result.Steps {
		status := string(s.Status)
		if s.Err != nil {
			status = "FAILED: " + s.Err.Error()
		}
		fmt.Printf("  step %-12s %s\n", name, status)
	}
}
