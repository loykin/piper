package template

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/loykin/piper/internal/listing"
	"time"
)

// ErrVersionExists is returned by Repository.Create when (project_id, name, version)
// already exists. Callers should map this to HTTP 409 Conflict.
var ErrVersionExists = errors.New("pipeline template version already exists")

// ErrVersionInUse is returned by Repository.Delete when a schedule still
// references the version: the database refuses the delete through the
// schedule's foreign key. Callers map it to HTTP 409.
var ErrVersionInUse = errors.New("pipeline template version is referenced by a schedule")

// Template is a versioned pipeline definition.
// (project_id, name, version) is the natural unique key.
// id is a UUID kept for stable external references (schedule.template_version_id).
type Template struct {
	ID          string   `db:"id"`
	ProjectID   string   `db:"project_id"`
	Name        string   `db:"name"`
	Version     int      `db:"version"`
	Description string   `db:"description"`
	Tags        []string `db:"-"`
	TagsJSON    string   `db:"tags"`
	YAML        string   `db:"yaml"`
	VolumeID    string   `db:"volume_id"`
	// CreatedBy is the user who saved the version, and ClientID the name the MCP
	// client gave when an agent did so for them; empty when a person did.
	CreatedBy string    `db:"created_by"`
	ClientID  string    `db:"client_id"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
	// Versions is how many versions the name has; only List reads it.
	Versions int `db:"versions"`
}

// AfterScan populates Tags from the raw TagsJSON string after a DB scan.
func (t *Template) AfterScan() {
	if t.TagsJSON == "" || t.TagsJSON == "null" {
		t.Tags = []string{}
		return
	}
	_ = json.Unmarshal([]byte(t.TagsJSON), &t.Tags)
	if t.Tags == nil {
		t.Tags = []string{}
	}
}

// MarshalTagsJSON encodes Tags into TagsJSON before a DB write.
func (t *Template) MarshalTagsJSON() {
	b, _ := json.Marshal(t.Tags)
	t.TagsJSON = string(b)
}

// Filter constrains a List query.
type Filter struct {
	Name   string // the versions of this template; "" is every template
	Latest bool   // only the newest version of each name
	listing.Query
}

// Repository is the persistence interface for Template records.
type Repository interface {
	// NextVersion returns max(version)+1 for the given (project_id, name).
	// Returns 1 if no versions exist yet.
	NextVersion(ctx context.Context, projectID, name string) (int, error)
	// VersionExists reports whether (project_id, name, version) has a row.
	// Submit uses it to reject an explicit version before writing objects.
	VersionExists(ctx context.Context, projectID, name string, version int) (bool, error)
	// Create inserts a new Template. t.Version must be set by the caller.
	// Returns ErrVersionExists on (project_id, name, version) conflict.
	Create(ctx context.Context, t *Template) error
	Get(ctx context.Context, projectID, id string) (*Template, error)
	List(ctx context.Context, projectID string, f Filter) (listing.Page[*Template], error)
	// LastByPerson is the id of the last version of t's name a person saved
	// before t, "" when there is none.
	LastByPerson(ctx context.Context, t *Template) (string, error)
	// Delete removes the version. Returns ErrVersionInUse when a schedule
	// references it.
	Delete(ctx context.Context, projectID, id string) error
}
