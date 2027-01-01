package project

import "time"

const DefaultID = "default"

// Project is a control-plane directory entry (project_directory).
type Project struct {
	ID            string    `db:"id"`
	Name          string    `db:"name"`
	Description   string    `db:"description"`
	OwnerMemberID string    `db:"owner_member_id"`
	CreatedAt     time.Time `db:"created_at"`
	UpdatedAt     time.Time `db:"updated_at"`
}

// ExecutionProject is an execution plane's own row for a project. Name,
// description and owner live only in the directory (Project).
type ExecutionProject struct {
	ID        string    `db:"id"`
	CreatedAt time.Time `db:"created_at"`
}
