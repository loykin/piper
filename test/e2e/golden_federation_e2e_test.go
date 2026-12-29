//go:build golden_e2e

// Golden path and boundary e2e through a Home and a remote Member
// (docs/architecture/overview.md §8 step 10, part B): two `piper server`
// processes from the built binary, configured as shipped — a
// control-plane-only Home (no runtime.type) with built-in auth, and one
// Member (deployment.mode: member) with the built-in store, enrolled over
// the zero-config TLS tunnel with a token from `piper member token`. Every
// request goes to the Home; the golden project and the other project are
// owned by the Member, so the flow, the boundary checks and the project
// delete all cross the tunnel, and the delete checks read the Home's
// control.db and the Member's execution.db, store, work and cache roots.
//
// k8s is not covered here: a Member in a cluster dialling a Home outside it
// needs a second deployment shape the k8s harness does not have.
package e2e

import (
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"testing"

	"github.com/loykin/piper/internal/testutil"
)

const (
	goldenHomeID      = "home-golden"
	goldenMemberID    = "member-golden"
	goldenMemberOther = "golden-other"
)

func TestGoldenPath_HomeMemberBaremetal(t *testing.T) {
	requireGoldenPython(t)
	env := goldenStartHomeMember(t, "baremetal", func(workloadPort, nbPort int) string {
		return fmt.Sprintf(`runtime:
  type: baremetal
  workload_addr: "127.0.0.1:%d"
notebook:
  notebooks_root: ./notebooks
  port_range: %d-%d
`, workloadPort, nbPort, nbPort+19)
	})
	runGoldenHomeMember(t, env)
}

func TestGoldenPath_HomeMemberDocker(t *testing.T) {
	host := goldenDockerHost(t)
	env := goldenStartHomeMember(t, "docker", func(workloadPort, nbPort int) string {
		// Containers reach the Member's own /store on its workload listener.
		return fmt.Sprintf(`  workload_key: %q
runtime:
  type: docker
  workload_addr: ":%d"
  workload_url: "http://%s:%d"
notebook:
  notebooks_root: ./notebooks
  port_range: %d-%d
`, goldenRandom(t), workloadPort, host, workloadPort, nbPort, nbPort+19)
	})
	runGoldenHomeMember(t, env)
}

// runGoldenHomeMember runs the golden path through the Home, creates the
// other project on the same Member, and runs the boundary checks.
func runGoldenHomeMember(t *testing.T, env goldenEnv) {
	t.Helper()
	flow := runGoldenPath(t, env)
	if t.Failed() {
		return
	}
	flow.c.expect(t, http.MethodPost, "/api/projects",
		map[string]string{"id": env.otherProject, "name": env.otherProject, "owner_member_id": env.owner}, http.StatusCreated, nil)
	runGoldenBoundary(t, env, flow)
}

// goldenStartHomeMember starts a control-plane-only Home and one Member of
// runtimeType that dials it. memberConfig returns the Member's runtime and
// notebook sections, preceded by any extra server.* keys (indented), for
// its workload port and first notebook port.
func goldenStartHomeMember(t *testing.T, runtimeType string, memberConfig func(workloadPort, nbPort int) string) goldenEnv {
	t.Helper()
	token := goldenMemberToken(t)
	homePort, tunnelPort, workloadPort := testutil.FreePort(t), testutil.FreePort(t), testutil.FreePort(t)
	nbPort := max(homePort, tunnelPort, workloadPort) + 1

	base, homeDir := goldenStartServer(t, fmt.Sprintf(`
version: 4
server:
  http_addr: "127.0.0.1:%d"
  data_dir: ./piper-data
deployment:
  mode: home
home:
  id: %s
  tunnel_addr: "127.0.0.1:%d"
  members:
    %s: %q
`, homePort, goldenHomeID, tunnelPort, goldenMemberID, token), homePort)

	// A Member has no control listener; its workload listener answers
	// /health.
	_, memberDir := goldenStartServer(t, fmt.Sprintf(`
version: 4
deployment:
  mode: member
  member_id: %s
home:
  id: %s
  url: "https://127.0.0.1:%d"
  enrollment_token: %q
server:
  data_dir: ./piper-data
%s`, goldenMemberID, goldenHomeID, tunnelPort, token, memberConfig(workloadPort, nbPort)), workloadPort)

	return goldenEnv{
		base:         base,
		runtime:      runtimeType,
		dataDir:      memberDir,
		controlDir:   homeDir,
		owner:        goldenMemberID,
		otherProject: goldenMemberOther,
	}
}

// goldenMemberToken generates an enrollment token the way an operator
// does, with `piper member token`.
func goldenMemberToken(t *testing.T) string {
	t.Helper()
	out, err := exec.Command(goldenBinary(t), "member", "token").Output()
	if err != nil {
		t.Fatalf("piper member token: %v", err)
	}
	token := strings.TrimSpace(string(out))
	if token == "" {
		t.Fatal("piper member token printed nothing")
	}
	return token
}
