package manifest

import (
	"reflect"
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

func TestServiceK8sSpecRefusesInExposureTemplates(t *testing.T) {
	cases := map[string]struct {
		template string
		wantErr  string // empty: accepted
	}{
		"service": {template: `service_template: {metadata: {labels: {a: b}, annotations: {c: d}}, spec: {type: NodePort, ports: [{port: 8080, nodePort: 30080}]}}`},
		"ingress": {template: `ingress_template: {spec: {ingressClassName: nginx, tls: [{hosts: [a.b], secretName: price-tls}], rules: [{host: a.b, http: {paths: [{path: /, pathType: Prefix}]}}]}}`},
		"empty":   {template: `ingress_template: {}`},

		"service name":           {`service_template: {metadata: {name: x}}`, "service_template: metadata.name"},
		"service namespace":      {`service_template: {metadata: {namespace: x}}`, "service_template: metadata.namespace"},
		"service finalizers":     {`service_template: {metadata: {finalizers: [x/y]}}`, "service_template: metadata.finalizers"},
		"service selector":       {`service_template: {spec: {selector: {app: x}}}`, "service_template: spec.selector"},
		"service targetPort":     {`service_template: {spec: {ports: [{port: 80}, {port: 81, targetPort: 90}]}}`, "service_template: spec.ports[1].targetPort"},
		"service ExternalName":   {`service_template: {spec: {type: ExternalName, externalName: a.b}}`, "ExternalName"},
		"service externalIPs":    {`service_template: {spec: {externalIPs: [1.1.1.1]}}`, "externalIPs"},
		"service unknown field":  {`service_template: {spec: {typ: NodePort}}`, `"typ"`},
		"service unknown top":    {`service_template: {kind: Service}`, `"kind"`},
		"ingress name":           {`ingress_template: {metadata: {name: x}}`, "ingress_template: metadata.name"},
		"ingress defaultBackend": {`ingress_template: {spec: {defaultBackend: {service: {name: x}}}}`, "ingress_template: spec.defaultBackend"},
		"ingress path backend":   {`ingress_template: {spec: {rules: [{http: {paths: [{path: /, backend: {service: {name: x}}}]}}]}}`, "ingress_template: spec.rules[0].http.paths[0].backend"},
		"ingress piper Secret":   {`ingress_template: {spec: {tls: [{secretName: piper-server-tls}]}}`, `"piper-server-tls"`},
		"ingress unknown field":  {`ingress_template: {spec: {hosts: [a.b]}}`, `"hosts"`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var spec ServiceK8sSpec
			err := yaml.Unmarshal([]byte("image: alpine\n"+tc.template), &spec)
			if err == nil {
				err = spec.Validate()
			}
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want one naming %s", err, tc.wantErr)
			}
		})
	}
}

func TestServiceK8sSpecExposureTemplatesRoundTrip(t *testing.T) {
	for _, text := range []string{
		"image: alpine",
		"service_template: {metadata: {annotations: {a: b}}, spec: {type: LoadBalancer, ports: [{port: 80, name: http}]}}",
		"ingress_template: {spec: {tls: [{secretName: s}], rules: [{host: a.b, http: {paths: [{path: /, pathType: Prefix}]}}]}}",
		"ingress_template: {}",
	} {
		var first, second ServiceK8sSpec
		if err := yaml.Unmarshal([]byte(text), &first); err != nil {
			t.Fatal(err)
		}
		raw, err := yaml.Marshal(first)
		if err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal(raw, &second); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if !reflect.DeepEqual(first, second) {
			t.Fatalf("%s came back as\n%s", text, raw)
		}
	}
}
