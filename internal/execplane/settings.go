package execplane

import "net/url"

// SystemSettings captures the current server-side capability state exposed to the UI.
type SystemSettings struct {
	ArtifactStore ArtifactStoreSettings `json:"artifact_store"`
	Runtime       RuntimeSettings       `json:"runtime"`
}

// RuntimeSettings identifies the direct in-process execution runtime this
// Piper server owns for pipeline, notebook, and serving workloads.
type RuntimeSettings struct {
	Type string `json:"type"`
	// Namespaces is runtime.namespaces for k8s: the only namespaces
	// workloads may use; forms default to the first.
	Namespaces []string `json:"namespaces,omitempty"`
}

// ArtifactStoreSettings describes the artifact store the server runs with.
// The store is required: the server does not start without one.
type ArtifactStoreSettings struct {
	Backend string `json:"backend"` // s3 | file | http | https
}

// Settings returns the current server capability state.
func (p *App) Settings() SystemSettings {
	var out SystemSettings
	if p == nil {
		return out
	}
	out.Runtime.Type = p.cfg.Runtime.Type
	if p.cfg.Runtime.Type == RuntimeK8s {
		out.Runtime.Namespaces = p.cfg.Runtime.K8s.Namespaces
	}
	out.ArtifactStore.Backend = storageScheme(p.storageURL)
	return out
}

func storageScheme(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Scheme
}
