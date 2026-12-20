package execplane

// SystemSettings captures the current server-side capability state exposed to the UI.
type SystemSettings struct {
	Runtime RuntimeSettings `json:"runtime"`
}

// RuntimeSettings identifies the direct in-process execution runtime this
// Piper server owns for pipeline, notebook, and serving workloads.
type RuntimeSettings struct {
	Type string `json:"type"`
	// Namespaces is runtime.namespaces for k8s: the only namespaces
	// workloads may use; forms default to the first.
	Namespaces []string `json:"namespaces,omitempty"`
}

// Settings returns the current server capability state.
func (p *App) Settings() SystemSettings {
	var out SystemSettings
	if p == nil {
		return out
	}
	out.Runtime = p.runtimeSettings
	return out
}
