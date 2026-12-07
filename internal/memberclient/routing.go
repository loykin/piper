package memberclient

import (
	"context"
	"fmt"

	"github.com/loykin/piper/internal/project"
)

// RoutingClient dispatches each call to the Member that owns the supplied
// ProjectRef. Resolution happens for every call so disconnects and
// reconnects are reflected without rebuilding the HTTP router.
type RoutingClient struct {
	Resolve func(project.ProjectRef) (Client, error)
}

func (c *RoutingClient) resolve(ref project.ProjectRef) (Client, error) {
	if c == nil || c.Resolve == nil {
		return nil, fmt.Errorf("memberclient: member resolver is not configured")
	}
	member, err := c.Resolve(ref)
	if err != nil {
		return nil, err
	}
	if member == nil {
		return nil, fmt.Errorf("memberclient: resolver returned no client for member %q", ref.MemberID)
	}
	return member, nil
}

func (c *RoutingClient) CreateProject(ctx context.Context, auth AuthContext, ref project.ProjectRef) error {
	m, err := c.resolve(ref)
	if err != nil {
		return err
	}
	return m.CreateProject(ctx, auth, ref)
}

func (c *RoutingClient) DeleteProject(ctx context.Context, auth AuthContext, ref project.ProjectRef) error {
	m, err := c.resolve(ref)
	if err != nil {
		return err
	}
	return m.DeleteProject(ctx, auth, ref)
}

var _ Client = (*RoutingClient)(nil)
