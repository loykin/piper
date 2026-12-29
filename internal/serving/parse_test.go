package serving

import (
	"strings"
	"testing"
)

const canonicalServiceYAML = `apiVersion: piper/v1
kind: ModelService
metadata:
  name: demo
spec:
  model:
    from_upload: resnet50
  run:
    command: [serve]
    port: 8080
  driver: {}
`

func TestParseRejectsUnknownAndWrongKind(t *testing.T) {
	if _, err := Parse([]byte(canonicalServiceYAML)); err != nil {
		t.Fatalf("canonical manifest: %v", err)
	}
	if _, err := Parse([]byte(strings.Replace(canonicalServiceYAML, "driver: {}", "driver: {}\n  typo: true", 1))); err == nil {
		t.Fatal("unknown field was accepted")
	}
	if _, err := Parse([]byte(strings.Replace(canonicalServiceYAML, "kind: ModelService", "kind: Service", 1))); err == nil {
		t.Fatal("wrong kind was accepted")
	}
	if _, err := Parse([]byte(strings.Replace(canonicalServiceYAML, "  run:\n", "  run:\n    prepare: [[a], []]\n", 1))); err == nil || !strings.Contains(err.Error(), "run.prepare[1] is empty") {
		t.Fatalf("an empty prepare: %v", err)
	}
}

func TestParseRequiresExactlyOneModelSource(t *testing.T) {
	both := strings.Replace(canonicalServiceYAML, "from_upload: resnet50", "from_upload: resnet50\n    from_artifact:\n      pipeline: train\n      step: export\n      artifact: model\n      run: latest", 1)
	if _, err := Parse([]byte(both)); err == nil || !strings.Contains(err.Error(), "exactly one") {
		t.Fatalf("both model sources: err = %v, want the exactly-one error", err)
	}
	neither := strings.Replace(canonicalServiceYAML, "    from_upload: resnet50\n", "    {}\n", 1)
	if _, err := Parse([]byte(neither)); err == nil || !strings.Contains(err.Error(), "exactly one") {
		t.Fatalf("no model source: err = %v, want the exactly-one error", err)
	}
	artifactOnly := strings.Replace(canonicalServiceYAML, "from_upload: resnet50", "from_artifact:\n      pipeline: train\n      step: export\n      artifact: model\n      run: latest", 1)
	if _, err := Parse([]byte(artifactOnly)); err != nil {
		t.Fatalf("from_artifact only: %v", err)
	}
}

// from_uri (a raw location, R2) is no longer a field: strict decoding
// rejects it as unknown.
func TestParseRejectsFromURI(t *testing.T) {
	for _, uri := range []string{"file:///etc", "s3://bucket/model", "https://example.com/model.tar"} {
		withURI := strings.Replace(canonicalServiceYAML, "from_upload: resnet50", "from_uri: "+uri, 1)
		if _, err := Parse([]byte(withURI)); err == nil || !strings.Contains(err.Error(), "field from_uri not found") {
			t.Fatalf("from_uri %s: err = %v, want an unknown-field error", uri, err)
		}
	}
}

func TestParseRejectsBadUploadName(t *testing.T) {
	for _, name := range []string{"Resnet", "-model", "a/b", "..", "'.hidden'", "'" + strings.Repeat("a", 129) + "'"} {
		bad := strings.Replace(canonicalServiceYAML, "from_upload: resnet50", "from_upload: "+name, 1)
		if _, err := Parse([]byte(bad)); err == nil || !strings.Contains(err.Error(), "invalid upload name") {
			t.Fatalf("from_upload %s: err = %v, want an invalid-name error", name, err)
		}
	}
	for _, name := range []string{"resnet50", "m", "bert-base.v2_1", strings.Repeat("a", 128)} {
		good := strings.Replace(canonicalServiceYAML, "from_upload: resnet50", "from_upload: "+name, 1)
		if _, err := Parse([]byte(good)); err != nil {
			t.Fatalf("from_upload %s: %v", name, err)
		}
	}
}

// The docker options only the notebook docker driver applies are not part of
// a ModelService's driver.docker block, so strict decoding rejects them
// instead of silently ignoring them.
func TestParseRejectsNotebookOnlyDockerFields(t *testing.T) {
	withDocker := func(extra string) string {
		return strings.Replace(canonicalServiceYAML, "driver: {}", "driver:\n    docker:\n      image: python:3.12\n"+extra, 1)
	}
	if _, err := Parse([]byte(withDocker(""))); err != nil {
		t.Fatalf("common docker fields: %v", err)
	}
	for _, field := range []string{"      volumes: [datasets]\n", "      read_only: true\n", "      network_mode: host\n"} {
		if _, err := Parse([]byte(withDocker(field))); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("driver.docker with %q: err = %v, want an unknown-field error", strings.TrimSpace(field), err)
		}
	}
}
