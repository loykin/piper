// Package e2e holds the black-box end-to-end suites that drive Piper from
// outside: the built binary (binary_e2e), the shipped server configuration
// on each runtime (golden_e2e), and a real Kubernetes cluster (k8s_e2e).
// Each suite is behind its own build tag; see the Makefile targets.
package e2e

// repoRoot is the repository root relative to this package, for the suites
// that build cmd/piper or read bin/, deploy/ and examples/.
const repoRoot = "../.."
