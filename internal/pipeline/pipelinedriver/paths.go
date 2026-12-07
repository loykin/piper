package pipelinedriver

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// Container-side fixed paths of the Docker driver. The agent's input and
// output roots are not here: internal/access plans them (ExecSpec.InputDir,
// ExecSpec.OutputDir).
const (
	ContainerResultDir = "/piper-runtime"
	ContainerPiperBin  = "/piper-tools/piper"
)

// RuntimeKey returns a stable runtime-safe identifier shared by all Drivers.
func RuntimeKey(runtimeID, runID, stepName string, attempt int) string {
	if attempt < 1 {
		attempt = 1
	}
	raw := fmt.Sprintf("%s-%s-%s-a%d", runtimeID, runID, stepName, attempt)
	var b strings.Builder
	for _, c := range strings.ToLower(raw) {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
			b.WriteRune(c)
		} else {
			b.WriteByte('-')
		}
	}
	key := strings.Trim(b.String(), "-")
	if len(key) <= 63 {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	suffix := "-" + hex.EncodeToString(sum[:4])
	return strings.TrimRight(key[:63-len(suffix)], "-") + suffix
}
