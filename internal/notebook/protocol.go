package notebook

// FSAccessState describes the accessibility of the volume at query time.
type FSAccessState string

const (
	FSAccessReady       FSAccessState = "ready"
	FSAccessUnavailable FSAccessState = "unavailable" // PVC lost or unrecoverable
)

// FSListFilesResponse carries the list of relative file paths and access state.
type FSListFilesResponse struct {
	Files     []string      `json:"files"`
	State     FSAccessState `json:"state,omitempty"`
	Truncated bool          `json:"truncated,omitempty"`
	Message   string        `json:"message,omitempty"`
}
