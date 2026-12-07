package membertunnel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/agentpb"
	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/project"
	"github.com/loykin/piper/internal/security"
)

// boundaryTransport is one way into a Member's Endpoint: the tunnel Client
// (remote Member) or InProcess (Local Member). Both must reject the same
// forged calls, because both hand every call to the same Endpoint.
type boundaryTransport struct {
	name     string
	homeID   string
	memberID string
	key      string
	call     func(method string, payload []byte) error
	endpoint *Endpoint
}

func boundaryTransports(t *testing.T, member memberclient.Client, projectAPI *fakeProjectClient) []boundaryTransport {
	t.Helper()
	key, err := deriveDelegationKey("secret", newNonce(), newNonce(), "home-1", "member-1")
	if err != nil {
		t.Fatal(err)
	}
	tunnel := &memberConn{endpoint: NewEndpoint("home-1", "member-1", key, member, projectAPI), streams: map[string]*tunnelStream{}}
	local := NewInProcess("home-1", member, projectAPI)
	return []boundaryTransport{
		{
			name: "tunnel", homeID: "home-1", memberID: "member-1", key: key, endpoint: tunnel.endpoint,
			call: func(method string, payload []byte) error {
				resp := tunnel.handle(context.Background(), &agentpb.MemberRPCCommand{RequestId: "1", Method: method, Payload: payload})
				if resp.Error != "" {
					return errors.New(resp.Error)
				}
				return nil
			},
		},
		{
			name: "in-process", homeID: "home-1", memberID: project.LocalMemberID, key: local.key, endpoint: local.endpoint,
			call: func(method string, payload []byte) error {
				_, err := local.roundTrip(context.Background(), method, payload)
				return err
			},
		},
	}
}

func signedDelete(t *testing.T, auth memberclient.AuthContext, ref project.ProjectRef, key string, now time.Time) memberclient.AuthContext {
	t.Helper()
	raw, err := json.Marshal(struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	signed, err := memberclient.SignDelegation(auth, ref, MethodDeleteProject, raw, key, now)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

// TestEndpointRejectsForgedCallsOverBothTransports: an unsigned call, a call
// for another owner, a tampered role, project, operation or payload, an
// expired delegation and a signature made with another key are all
// rejected before the Member runs anything, for a remote and for the Local
// Member alike. So are a delegation signed with the enrollment token and a
// replay of an accepted delegation.
func TestEndpointRejectsForgedCallsOverBothTransports(t *testing.T) {
	var reached int
	reach := func(context.Context, memberclient.AuthContext, project.ProjectRef) error {
		reached++
		return nil
	}
	member := &fakeMember{createProjectFn: reach, deleteProjectFn: reach}
	for _, tr := range boundaryTransports(t, member, &fakeProjectClient{}) {
		t.Run(tr.name, func(t *testing.T) {
			ref := project.ProjectRef{HomeID: tr.homeID, MemberID: tr.memberID, ProjectID: "project-1"}
			auth := memberclient.AuthContext{ActorID: "user-1", Role: security.ProjectRoleViewer}
			encode := func(auth memberclient.AuthContext, ref project.ProjectRef, req any) []byte {
				payload, err := encodeCall(auth, ref, req)
				if err != nil {
					t.Fatal(err)
				}
				return payload
			}
			valid := signedDelete(t, auth, ref, tr.key, time.Now())
			reached = 0
			if err := tr.call(MethodDeleteProject, encode(valid, ref, struct{}{})); err != nil || reached != 1 {
				t.Fatalf("valid call: err=%v reached=%d", err, reached)
			}

			otherOwner := ref
			otherOwner.MemberID = "member-other"
			otherHome := ref
			otherHome.HomeID = "home-other"
			otherProject := ref
			otherProject.ProjectID = "project-2"
			escalated := valid
			escalated.Role = security.ProjectRoleAdmin
			otherActor := valid
			otherActor.ActorID = "user-2"
			expired := signedDelete(t, auth, ref, tr.key, time.Now().Add(-2*memberclient.DelegationTTL))
			foreignKey := signedDelete(t, auth, ref, "another-key", time.Now())
			// The enrollment token is never the signing key.
			tokenKey := signedDelete(t, auth, ref, "secret", time.Now())
			cases := []struct {
				name, method, want string
				payload            []byte
			}{
				{"unsigned", MethodDeleteProject, "missing delegated authorization", encode(memberclient.AuthContext{}, ref, struct{}{})},
				{"another owner", MethodDeleteProject, "owner does not match", encode(valid, otherOwner, struct{}{})},
				{"another home", MethodDeleteProject, "owner does not match", encode(valid, otherHome, struct{}{})},
				{"another project", MethodDeleteProject, "invalid delegated authorization signature", encode(valid, otherProject, struct{}{})},
				{"tampered role", MethodDeleteProject, "invalid delegated authorization signature", encode(escalated, ref, struct{}{})},
				{"tampered actor", MethodDeleteProject, "invalid delegated authorization signature", encode(otherActor, ref, struct{}{})},
				{"tampered payload", MethodDeleteProject, "payload mismatch", encode(valid, ref, map[string]string{"x": "y"})},
				{"another operation", MethodCreateProject, "operation mismatch", encode(valid, ref, struct{}{})},
				{"expired", MethodDeleteProject, "expired", encode(expired, ref, struct{}{})},
				{"another key", MethodDeleteProject, "invalid delegated authorization signature", encode(foreignKey, ref, struct{}{})},
				{"enrollment token as key", MethodDeleteProject, "invalid delegated authorization signature", encode(tokenKey, ref, struct{}{})},
				{"replayed", MethodDeleteProject, "already used", encode(valid, ref, struct{}{})},
			}
			for _, tc := range cases {
				reached = 0
				err := tr.call(tc.method, tc.payload)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("%s: error = %v, want %q", tc.name, err, tc.want)
				}
				if reached != 0 {
					t.Errorf("%s: the Member ran the forged call", tc.name)
				}
			}
		})
	}
}

// TestEndpointHTTPStreamIsBoundToTheSignedRequest: a stream delegation
// opens only the request it was signed for, and only while it is valid.
func TestEndpointHTTPStreamIsBoundToTheSignedRequest(t *testing.T) {
	var reached int
	projectAPI := &fakeProjectClient{streamFn: func(_ context.Context, _ memberclient.AuthContext, _ project.ProjectRef, w http.ResponseWriter, _ *http.Request) error {
		reached++
		w.WriteHeader(http.StatusNoContent)
		return nil
	}}
	for _, tr := range boundaryTransports(t, &fakeMember{}, projectAPI) {
		t.Run(tr.name, func(t *testing.T) {
			ref := project.ProjectRef{HomeID: tr.homeID, MemberID: tr.memberID, ProjectID: "project-1"}
			auth := memberclient.AuthContext{ActorID: "user-1", Role: security.ProjectRoleMember}
			signedFor := httptest.NewRequest(http.MethodGet, "/projects/project-1/schedules?limit=1", nil)
			for _, tc := range []struct {
				name   string
				req    *http.Request
				status int
			}{
				{"signed request", httptest.NewRequest(http.MethodGet, "/projects/project-1/schedules?limit=1", nil), http.StatusNoContent},
				{"another path", httptest.NewRequest(http.MethodGet, "/projects/project-2/schedules?limit=1", nil), http.StatusForbidden},
				{"another method", httptest.NewRequest(http.MethodDelete, "/projects/project-1/schedules?limit=1", nil), http.StatusForbidden},
				{"another query", httptest.NewRequest(http.MethodGet, "/projects/project-1/schedules?limit=2", nil), http.StatusForbidden},
			} {
				reached = 0
				payload, err := signedHTTPPayload(auth, ref, signedFor, tr.key)
				if err != nil {
					t.Fatal(err)
				}
				handler, err := tr.endpoint.OpenHTTP(context.Background(), payload)
				if err != nil {
					t.Fatal(err)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, tc.req)
				if rec.Code != tc.status || (tc.status == http.StatusForbidden) != (reached == 0) {
					t.Errorf("%s: status=%d reached=%d, want %d", tc.name, rec.Code, reached, tc.status)
				}
			}

			replayed, err := signedHTTPPayload(auth, ref, signedFor, tr.key)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tr.endpoint.OpenHTTP(context.Background(), replayed); err != nil {
				t.Fatal(err)
			}
			if _, err := tr.endpoint.OpenHTTP(context.Background(), replayed); err == nil || !strings.Contains(err.Error(), "already used") {
				t.Errorf("replayed stream delegation: err = %v", err)
			}

			raw, _ := json.Marshal(httpOpenRequest{Method: http.MethodGet, Path: "/projects/project-1/schedules"})
			expired, err := memberclient.SignDelegation(auth, ref, MethodProjectHTTP, raw, tr.key, time.Now().Add(-2*memberclient.DelegationTTL))
			if err != nil {
				t.Fatal(err)
			}
			expiredPayload, _ := encodeCall(expired, ref, httpOpenRequest{Method: http.MethodGet, Path: "/projects/project-1/schedules"})
			if _, err := tr.endpoint.OpenHTTP(context.Background(), expiredPayload); err == nil || !strings.Contains(err.Error(), "expired") {
				t.Errorf("expired stream delegation: err = %v", err)
			}
			otherProject := ref
			otherProject.ProjectID = "project-2"
			forged, _ := encodeCall(mustSignHTTP(t, auth, ref, raw, tr.key), otherProject, httpOpenRequest{Method: http.MethodGet, Path: "/projects/project-1/schedules"})
			if _, err := tr.endpoint.OpenHTTP(context.Background(), forged); err == nil {
				t.Error("stream delegation re-bound to another project was accepted")
			}
		})
	}
}

func mustSignHTTP(t *testing.T, auth memberclient.AuthContext, ref project.ProjectRef, raw []byte, key string) memberclient.AuthContext {
	t.Helper()
	signed, err := memberclient.SignDelegation(auth, ref, MethodProjectHTTP, raw, key, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

// TestInProcessDelegatesTheHomeDecision: the Local Member receives the
// actor and role the Home resolved, and the in-process HTTP stream strips
// Piper's credentials like the tunnel does.
func TestInProcessDelegatesTheHomeDecision(t *testing.T) {
	var got memberclient.AuthContext
	var gotRef project.ProjectRef
	member := &fakeMember{deleteProjectFn: func(_ context.Context, auth memberclient.AuthContext, ref project.ProjectRef) error {
		got, gotRef = auth, ref
		return nil
	}}
	var header http.Header
	projectAPI := &fakeProjectClient{streamFn: func(_ context.Context, _ memberclient.AuthContext, _ project.ProjectRef, w http.ResponseWriter, r *http.Request) error {
		header = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
		return nil
	}}
	local := NewInProcess("home-1", member, projectAPI)
	ref := project.ProjectRef{HomeID: "home-1", MemberID: project.LocalMemberID, ProjectID: "project-1"}
	if err := local.DeleteProject(context.Background(), memberclient.AuthContext{ActorID: "user-1", Role: security.ProjectRoleMember}, ref); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if got.ActorID != "user-1" || got.Role != security.ProjectRoleMember || got.Signature == "" || gotRef != ref {
		t.Fatalf("Member saw auth=%+v ref=%+v", got, gotRef)
	}

	req := httptest.NewRequest(http.MethodGet, "/projects/project-1/notebooks/demo/proxy/lab", nil)
	req.Header.Set("Authorization", "Bearer piper-jwt")
	rec := httptest.NewRecorder()
	if err := local.ServeProjectHTTP(context.Background(), memberclient.AuthContext{Role: security.ProjectRoleViewer}, ref, rec, req); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || header.Get("Authorization") != "" || req.Header.Get("Authorization") == "" {
		t.Fatalf("status=%d Member Authorization=%q caller Authorization=%q", rec.Code, header.Get("Authorization"), req.Header.Get("Authorization"))
	}

	// A ref for another Member is not this transport's to sign for.
	other := ref
	other.MemberID = "member-1"
	if err := local.DeleteProject(context.Background(), memberclient.AuthContext{}, other); err == nil {
		t.Fatal("in-process transport delivered a call addressed to another Member")
	}
}
