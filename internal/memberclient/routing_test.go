package memberclient

import (
	"context"
	"errors"
	"testing"

	"github.com/loykin/piper/internal/project"
)

type routingStub struct {
	Client
	refs []project.ProjectRef
}

func (s *routingStub) DeleteProject(_ context.Context, _ AuthContext, ref project.ProjectRef) error {
	s.refs = append(s.refs, ref)
	return nil
}

func TestRoutingClientResolvesEveryRequest(t *testing.T) {
	first, second := &routingStub{}, &routingStub{}
	current := Client(first)
	router := &RoutingClient{Resolve: func(project.ProjectRef) (Client, error) { return current, nil }}
	ref := project.ProjectRef{HomeID: "home-1", MemberID: "member-1", ProjectID: "project-1"}

	if err := router.DeleteProject(context.Background(), AuthContext{}, ref); err != nil {
		t.Fatal(err)
	}
	current = second
	if err := router.DeleteProject(context.Background(), AuthContext{}, ref); err != nil {
		t.Fatal(err)
	}
	if len(first.refs) != 1 || len(second.refs) != 1 || second.refs[0] != ref {
		t.Fatalf("project ref was not preserved: first=%v second=%v", first.refs, second.refs)
	}
}

func TestRoutingClientReturnsResolverError(t *testing.T) {
	want := errors.New("member unavailable")
	router := &RoutingClient{Resolve: func(project.ProjectRef) (Client, error) { return nil, want }}
	if err := router.CreateProject(context.Background(), AuthContext{}, project.ProjectRef{MemberID: "offline"}); !errors.Is(err, want) {
		t.Fatalf("CreateProject error = %v, want %v", err, want)
	}
}
