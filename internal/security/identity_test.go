package security

import "testing"

func TestProjectRoleStringRoundTrips(t *testing.T) {
	for _, role := range []ProjectRole{ProjectRoleViewer, ProjectRoleMember, ProjectRoleAdmin} {
		parsed, err := ParseProjectRole(role.String())
		if err != nil || parsed != role {
			t.Fatalf("ParseProjectRole(%q) = %v, %v; want %v", role.String(), parsed, err, role)
		}
	}
	for _, bad := range []string{"", "owner", "Admin", " viewer"} {
		if role, err := ParseProjectRole(bad); err == nil {
			t.Fatalf("ParseProjectRole(%q) = %v, want an error", bad, role)
		}
	}
}
