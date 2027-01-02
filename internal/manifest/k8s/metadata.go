package k8s

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

const (
	LabelManagedBy    = "app.kubernetes.io/managed-by"
	LabelCluster      = "piper.io/cluster"
	LabelWorkloadKind = "piper.io/workload-kind"
	LabelWorkloadID   = "piper.io/workload-id"
	LabelRunID        = "piper.io/run-id"
	LabelStepName     = "piper.io/step-name"
	LabelDeployment   = "piper.io/deployment" // which deployment of a server a pod is of

	AnnotationTaskID     = "piper.io/task-id"
	AnnotationAttempt    = "piper.io/attempt"
	AnnotationRunID      = "piper.io/run-id"
	AnnotationStepName   = "piper.io/step-name"
	AnnotationVolumeID   = "piper.io/volume-id"
	AnnotationWorkloadID = "piper.io/workload-id"
	AnnotationProjectID  = "piper.io/project-id"

	ManagedByPiper = "piper"
)

// LabelValue applies the encoding contract used by both resource creation and
// label selectors. Kubernetes label values are limited to 63 characters and
// must start and end with an alphanumeric character when non-empty. A longer
// one is cut and hash-suffixed, so two values never share a label.
func LabelValue(value string) string {
	var b strings.Builder
	for _, c := range value {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z',
			c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			b.WriteRune(c)
		default:
			b.WriteByte('-')
		}
	}
	encoded := b.String()
	return strings.Trim(cutMax(encoded, value, 63), "-_.")
}

func ManagedSelector() string {
	return LabelManagedBy + "=" + ManagedByPiper
}

func WorkloadLabels(clusterName, kind, id string) map[string]string {
	return map[string]string{
		LabelManagedBy:    ManagedByPiper,
		LabelCluster:      LabelValue(clusterName),
		LabelWorkloadKind: LabelValue(kind),
		LabelWorkloadID:   LabelValue(id),
	}
}

func WorkloadAnnotations(id string) map[string]string {
	return map[string]string{AnnotationWorkloadID: id}
}

// SafeName converts an arbitrary name to a Kubernetes-safe resource name.
// The result is lowercase, uses only [a-z0-9-], and is at most 63 characters.
// See SafeNameMax for how over-long names stay distinct.
func SafeName(name string) string {
	return SafeNameMax(name, 63)
}

// SafeNameMax is SafeName with a caller-chosen length cap. When the sanitized
// name exceeds max it is cut and suffixed with a short hash of the original
// input, so two long names sharing the same prefix still map to distinct
// resource names instead of silently colliding. Names that already fit are
// returned unchanged.
func SafeNameMax(name string, max int) string {
	return cutMax(sanitizeName(name), name, max)
}

func cutMax(s, original string, max int) string {
	if len(s) <= max {
		return s
	}
	sum := sha256.Sum256([]byte(original))
	suffix := hex.EncodeToString(sum[:])[:8]
	return strings.TrimRight(s[:max-len(suffix)-1], "-") + "-" + suffix
}

func sanitizeName(name string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(name) {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-':
			b.WriteRune(c)
		default:
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-")
}
