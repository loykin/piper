package commands

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	cliconfig "github.com/loykin/piper/cmd/piper/config"
)

func TestServerCommandHasNoOperationalFlags(t *testing.T) {
	cmd := newServerCmd(cliconfig.NewLoader(), nil)
	if cmd.HasAvailableLocalFlags() {
		t.Fatalf("server command should be config-only, got flags:\n%s", cmd.LocalNonPersistentFlags().FlagUsages())
	}
}

func TestRunCommandHasNoOperationalFlags(t *testing.T) {
	cmd := newRunCmd(cliconfig.NewLoader(), nil)
	if cmd.HasAvailableLocalFlags() {
		t.Fatalf("run command should be config-only, got flags:\n%s", cmd.LocalNonPersistentFlags().FlagUsages())
	}
}

func TestResolveMemberIDUsesConfiguredValue(t *testing.T) {
	root := cliconfig.RootConfig{Deployment: cliconfig.DeploymentConfig{MemberID: "member-explicit"}}
	if got := resolveMemberID(root); got != "member-explicit" {
		t.Fatalf("resolveMemberID = %q, want member-explicit", got)
	}
}

func TestResolveMemberIDGeneratesDefaultWhenEmpty(t *testing.T) {
	root := cliconfig.RootConfig{}
	got := resolveMemberID(root)
	if got == "" {
		t.Fatal("resolveMemberID returned empty string")
	}
	if got2 := resolveMemberID(root); got2 != got {
		t.Fatalf("resolveMemberID not stable across calls: %q != %q", got, got2)
	}
}

// `piper member token` prints one fresh token of 32 random bytes,
// base64url: 43 characters.
func TestMemberTokenCommand(t *testing.T) {
	var tokens []string
	for range 2 {
		cmd := newMemberCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs([]string{"token"})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		token := strings.TrimSuffix(out.String(), "\n")
		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || len(raw) != 32 || len(token) != 43 {
			t.Fatalf("token %q: %d bytes, err %v", token, len(raw), err)
		}
		tokens = append(tokens, token)
	}
	if tokens[0] == tokens[1] {
		t.Fatal("two runs printed the same token")
	}
}

// A token shorter than membertunnel.MinTokenBytes is warned about, not
// rejected, on the Home (per member) and on a Member.
func TestEnrollmentTokenWarnings(t *testing.T) {
	long := strings.Repeat("x", 32)
	home := cliconfig.RootConfig{Home: cliconfig.HomeConfig{Members: map[string]string{"member-b": "short", "member-a": "tiny", "member-c": long}}}
	warnings := enrollmentTokenWarnings(home)
	if len(warnings) != 2 || !strings.Contains(warnings[0], "home.members[member-a]") || !strings.Contains(warnings[1], "home.members[member-b]") || !strings.Contains(warnings[0], "piper member token") {
		t.Fatalf("Home warnings = %q", warnings)
	}
	member := cliconfig.RootConfig{Deployment: cliconfig.DeploymentConfig{Mode: cliconfig.DeploymentModeMember}, Home: cliconfig.HomeConfig{EnrollmentToken: "short"}}
	if warnings := enrollmentTokenWarnings(member); len(warnings) != 1 || !strings.Contains(warnings[0], "home.enrollment_token") {
		t.Fatalf("Member warnings = %q", warnings)
	}
	member.Home.EnrollmentToken = long
	if warnings := enrollmentTokenWarnings(member); len(warnings) != 0 {
		t.Fatalf("a 32-byte token warned: %q", warnings)
	}
}
