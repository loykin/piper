package membertunnel

import (
	"context"
	"fmt"

	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/project"
)

// dispatch routes one MemberRPCCommand to the corresponding
// memberclient.Client method on the Member's own implementation. Only
// Endpoint.Call reaches it, after the call's delegation has been verified.
// Both methods carry no request body and answer an empty object.
func dispatch(ctx context.Context, member memberclient.Client, method string, payload []byte) ([]byte, error) {
	var fn func(context.Context, memberclient.AuthContext, project.ProjectRef) error
	switch method {
	case MethodCreateProject:
		fn = member.CreateProject
	case MethodDeleteProject:
		fn = member.DeleteProject
	default:
		return nil, fmt.Errorf("membertunnel: unknown method %q", method)
	}
	env, err := decodeCall[struct{}](payload)
	if err != nil {
		return nil, err
	}
	if err := fn(ctx, env.Auth, env.Ref); err != nil {
		return nil, err
	}
	return []byte("{}"), nil
}
