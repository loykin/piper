package execplane

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestOpenAPIErrorResponsesReferenceError fails when an operation documents
// a 4xx or 5xx answer whose JSON body is not the Error schema. Every error
// the server writes is an httpx.ErrorResponse (TestErrorBodiesAreErrorResponse),
// so the spec has one error shape and clients parse it once.
func TestOpenAPIErrorResponsesReferenceError(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, "docs", "reference", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	type operation struct {
		Responses map[string]struct {
			Content map[string]struct {
				Schema map[string]any `yaml:"schema"`
			} `yaml:"content"`
		} `yaml:"responses"`
	}
	var paths []string
	for p := range spec.Paths {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	errorAnswers := 0
	for _, p := range paths {
		for method, node := range spec.Paths[p] {
			if method == "parameters" {
				continue
			}
			var op operation
			if err := node.Decode(&op); err != nil {
				t.Fatalf("%s %s: %v", method, p, err)
			}
			for status, resp := range op.Responses {
				if !strings.HasPrefix(status, "4") && !strings.HasPrefix(status, "5") {
					continue
				}
				errorAnswers++
				where := fmt.Sprintf("%s %s %s", strings.ToUpper(method), p, status)
				body, ok := resp.Content["application/json"]
				if !ok || len(resp.Content) != 1 {
					t.Errorf("%s: an error answer has exactly one body, application/json $ref Error", where)
					continue
				}
				if !isRefTo(body.Schema, "Error") {
					t.Errorf("%s: body %v, want $ref Error", where, body.Schema)
				}
			}
		}
	}
	if errorAnswers == 0 {
		t.Fatal("no 4xx/5xx answers found; the spec walk is broken")
	}
}

// TestErrorBodiesAreErrorResponse fails when non-test Go writes an error
// body as a map or a JSON literal instead of httpx.ErrorResponse (through
// httpx.Error, httpx.AbortError, or c.JSON with the struct when it carries
// a code). The struct is the Go side of the OpenAPI Error schema
// (TestOpenAPISchemasMatchGoTypes); a map escapes that comparison.
func TestErrorBodiesAreErrorResponse(t *testing.T) {
	ls := exec.Command("git", "ls-files", "*.go")
	ls.Dir = repoRoot
	out, err := ls.Output()
	if err != nil {
		t.Skip("git not available:", err)
	}
	mapBody := regexp.MustCompile(`(gin\.H|map\[string\](string|any|interface\{\}))\{\s*"error"\s*:`)
	literal := regexp.MustCompile("`\\{\"error\":")
	for _, file := range strings.Fields(string(out)) {
		if strings.HasSuffix(file, "_test.go") || strings.HasPrefix(file, "examples/") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(repoRoot, file))
		if os.IsNotExist(err) {
			continue // deleted in the working tree
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range mapBody.FindAll(src, -1) {
			t.Errorf("%s: error body built as a map — use httpx.Error / httpx.ErrorResponse: %s", file, m)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			if literal.MatchString(line) {
				t.Errorf("%s:%d: error body built by hand — use httpx.Error / httpx.ErrorResponse: %s", file, i+1, strings.TrimSpace(line))
			}
		}
	}
}
