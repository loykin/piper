package membertunnel

import (
	"context"

	"github.com/loykin/piper/internal/memberclient"
	"github.com/loykin/piper/internal/project"
)

// fakeMember is a configurable memberclient.Client double for this
// package's tests.
type fakeMember struct {
	createProjectFn func(context.Context, memberclient.AuthContext, project.ProjectRef) error
	deleteProjectFn func(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef) error
}

func (f *fakeMember) CreateProject(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef) error {
	if f.createProjectFn != nil {
		return f.createProjectFn(ctx, auth, ref)
	}
	return nil
}

func (f *fakeMember) DeleteProject(ctx context.Context, auth memberclient.AuthContext, ref project.ProjectRef) error {
	if f.deleteProjectFn != nil {
		return f.deleteProjectFn(ctx, auth, ref)
	}
	return nil
}

var _ memberclient.Client = (*fakeMember)(nil)
