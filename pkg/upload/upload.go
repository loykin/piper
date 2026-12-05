// Package upload holds the uploads table: a named, write-once folder of
// files a user stored in a project (docs/design/project-isolation.md §2.1).
// The row is the only "this upload exists" fact; its files live under
// objectkey.Upload(project, id) and are written before the row is inserted.
package upload

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// ErrNameTaken is returned by Repository.Create when the project already has
// an upload with this name. Callers answer 409.
var ErrNameTaken = errors.New("upload name already exists")

var nameRule = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)

// ValidateName reports whether name is a valid upload name: one path
// segment matching [a-z0-9][a-z0-9._-]{0,127}.
func ValidateName(name string) error {
	if !nameRule.MatchString(name) {
		return fmt.Errorf("invalid upload name %q: use 1-128 characters of a-z, 0-9, '.', '_' or '-', starting with a letter or digit", name)
	}
	return nil
}

// Upload is one row of the uploads table.
type Upload struct {
	ProjectID string    `json:"project_id" db:"project_id"`
	ID        string    `json:"id"         db:"id"`
	Name      string    `json:"name"       db:"name"`
	FileCount int       `json:"file_count" db:"file_count"`
	SizeBytes int64     `json:"size_bytes" db:"size_bytes"`
	CreatedBy string    `json:"created_by" db:"created_by"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
}

// Repository persists upload rows. There is no update: an upload never
// changes after it is created.
type Repository interface {
	// Create inserts u. It returns ErrNameTaken when (project_id, name)
	// already exists.
	Create(ctx context.Context, u *Upload) error
	// GetByName returns (nil, nil) when the project has no upload of that name.
	GetByName(ctx context.Context, projectID, name string) (*Upload, error)
	// List returns the project's uploads by name. limit 0 returns all.
	List(ctx context.Context, projectID string, limit, offset int) ([]*Upload, error)
	Count(ctx context.Context, projectID string) (int, error)
	Delete(ctx context.Context, projectID, id string) error
}
