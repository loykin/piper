package federation

import (
	"context"
	"fmt"
	"time"

	"github.com/loykin/piper/internal/project"
)

// Service wraps the federation Repository — the business-logic layer behind
// the piper.Piper federation methods and the /api/federation routes.
type Service struct {
	repo Repository
}

// NewService creates a federation Service.
func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

// CreateProject creates a project record through the federation audit path.
func (s *Service) CreateProject(ctx context.Context, homeID string, value *project.Project, actorID string) error {
	if s.repo == nil {
		return fmt.Errorf("federation repository is unavailable")
	}
	return s.repo.CreateProject(ctx, homeID, value, actorID)
}

// SyncMembers reconciles Home's non-secret Member directory with the
// configured enrollment identities. Previously configured Members remain as
// disabled history records; all connections start offline after restart.
func (s *Service) SyncMembers(ctx context.Context, homeID string, memberIDs []string) error {
	if s.repo == nil {
		return fmt.Errorf("federation repository is unavailable")
	}
	return s.repo.SyncConfiguredMembers(ctx, homeID, memberIDs, time.Now().UTC())
}

// SetMemberConnected atomically updates the Member directory and appends its
// connection audit event.
func (s *Service) SetMemberConnected(ctx context.Context, homeID, memberID string, connected bool) error {
	if s.repo == nil {
		return fmt.Errorf("federation repository is unavailable")
	}
	return s.repo.SetMemberConnected(ctx, homeID, memberID, connected, time.Now().UTC())
}
