package manifest

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// pod_template must not reach Piper's own Secrets (piper-*) or node files
// (hostPath): docs/design/project-isolation.md §6, Decision 5.
func TestDriverK8sSpecValidatePodTemplate(t *testing.T) {
	cases := map[string]struct {
		podTemplate string
		wantErr     string
	}{
		"plain": {podTemplate: `
spec:
  volumes:
    - name: data
      emptyDir: {}
    - name: own
      secret: {secretName: team-secret}
  containers:
    - name: side
      envFrom:
        - secretRef: {name: team-secret}
`},
		"hostPath": {wantErr: "hostPath", podTemplate: `
spec:
  volumes:
    - name: node
      hostPath: {path: /var/lib}
`},
		"secret volume": {wantErr: `"piper-run-1-train-a1-task"`, podTemplate: `
spec:
  volumes:
    - name: steal
      secret: {secretName: piper-run-1-train-a1-task}
`},
		"projected secret": {wantErr: `"piper-svc-x-access"`, podTemplate: `
spec:
  volumes:
    - name: steal
      projected:
        sources:
          - secret: {name: piper-svc-x-access}
`},
		"env secretKeyRef in init container": {wantErr: `"piper-a"`, podTemplate: `
spec:
  initContainers:
    - name: init
      env:
        - name: T
          valueFrom:
            secretKeyRef: {name: piper-a, key: task.json}
`},
		"envFrom secretRef": {wantErr: `"piper-b"`, podTemplate: `
spec:
  containers:
    - name: side
      envFrom:
        - secretRef: {name: piper-b}
`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var spec DriverK8sSpec
			if err := yaml.Unmarshal([]byte("image: alpine\npod_template:"+indent(tc.podTemplate)), &spec); err != nil {
				t.Fatal(err)
			}
			err := spec.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate() = %v, want an error naming %s", err, tc.wantErr)
			}
		})
	}
}

func indent(s string) string {
	return strings.ReplaceAll(s, "\n", "\n  ")
}
