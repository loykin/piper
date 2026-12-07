package membertunnel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/project"
)

type fakeProjectClient struct {
	streamFn func(context.Context, memberclient.AuthContext, project.ProjectRef, http.ResponseWriter, *http.Request) error
}

func (f *fakeProjectClient) ServeProjectHTTP(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef, w http.ResponseWriter, req *http.Request) error {
	if f.streamFn == nil {
		return fmt.Errorf("stream not configured")
	}
	return f.streamFn(ctx, auth, ref, w, req)
}

func TestDispatchCreateProject(t *testing.T) {
	var got project.ProjectRef
	member := &fakeMember{createProjectFn: func(_ context.Context, _ memberclient.AuthContext, ref project.ProjectRef) error {
		got = ref
		return nil
	}}
	ref := project.ProjectRef{HomeID: "home", MemberID: "member-a", ProjectID: "p1"}
	payload, err := encodeCall(memberclient.AuthContext{}, ref, struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dispatch(context.Background(), member, MethodCreateProject, payload); err != nil {
		t.Fatal(err)
	}
	if got != ref {
		t.Fatalf("CreateProject ref = %+v, want %+v", got, ref)
	}
}

func TestDispatchDeleteProject(t *testing.T) {
	var got project.ProjectRef
	member := &fakeMember{deleteProjectFn: func(_ context.Context, _ memberclient.AuthContext, ref project.ProjectRef) error {
		got = ref
		return nil
	}}
	ref := project.ProjectRef{HomeID: "home", MemberID: "member-a", ProjectID: "p1"}
	payload, err := encodeCall(memberclient.AuthContext{}, ref, struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dispatch(context.Background(), member, MethodDeleteProject, payload); err != nil {
		t.Fatal(err)
	}
	if got != ref {
		t.Fatalf("DeleteProject ref = %+v, want %+v", got, ref)
	}
}

func TestDispatchPropagatesError(t *testing.T) {
	member := &fakeMember{deleteProjectFn: func(context.Context, memberclient.AuthContext, project.ProjectRef) error {
		return errors.New("delete project: disk full")
	}}
	payload, err := encodeCall(memberclient.AuthContext{}, project.ProjectRef{}, struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = dispatch(context.Background(), member, MethodDeleteProject, payload)
	if err == nil || err.Error() != "delete project: disk full" {
		t.Fatalf("err = %v", err)
	}
}

func TestDispatchUnknownMethod(t *testing.T) {
	_, err := dispatch(context.Background(), &fakeMember{}, "NoSuchMethod", []byte(`{}`))
	if err == nil {
		t.Fatal("expected error for unknown method")
	}
}
