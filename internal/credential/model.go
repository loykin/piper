package credential

import "time"

type Kind string

const (
	KindGeneric Kind = "generic"
	KindGit     Kind = "git"
	KindS3      Kind = "s3"
	KindSlack   Kind = "slack"
	KindWebhook Kind = "webhook"
	KindMlflow  Kind = "mlflow"
)

type Metadata struct {
	ProjectID       string     `db:"project_id"`
	Name            string     `db:"name"`
	Kind            Kind       `db:"kind"`
	Endpoint        string     `db:"endpoint"`
	Keys            []string   `db:"-"`
	Disabled        bool       `db:"disabled"`
	LastUsedAt      *time.Time `db:"last_used_at"`
	LastTestedAt    *time.Time `db:"last_tested_at"`
	LastTestOK      *bool      `db:"last_test_ok"`
	LastTestMessage string     `db:"last_test_message"`
	CreatedAt       time.Time  `db:"created_at"`
	UpdatedAt       time.Time  `db:"updated_at"`
}

type Value struct {
	Data map[string]string `json:"data"`
}

type Record struct {
	Metadata
	KeysJSON string `db:"keys_json"`
}

type CreateRequest struct {
	Name     string            `json:"name"`
	Kind     Kind              `json:"kind"`
	Endpoint string            `json:"endpoint,omitempty"`
	Data     map[string]string `json:"data"`
}

type RotateRequest struct {
	Data map[string]string `json:"data"`
}

type PatchRequest struct {
	Enabled  *bool   `json:"enabled,omitempty"`
	Endpoint *string `json:"endpoint,omitempty"`
}

type TestRequest struct {
	Repo string `json:"repo,omitempty"`
}

type TestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

type NotificationCredential struct {
	Kind Kind
	Data map[string]string
}
