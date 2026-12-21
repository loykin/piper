package execplane

// SystemSettings captures the current server-side capability state exposed to the UI.
type SystemSettings struct {
	Runtime      RuntimeSettings      `json:"runtime"`
	Integrations IntegrationsSettings `json:"integrations"`
}

// RuntimeSettings identifies the direct in-process execution runtime this
// Piper server owns for pipeline, notebook, and serving workloads.
type RuntimeSettings struct {
	Type string `json:"type"`
	// Namespaces is runtime.namespaces for k8s: the only namespaces
	// workloads may use; forms default to the first.
	Namespaces []string `json:"namespaces,omitempty"`
}

// IntegrationsSettings reports the integrations.* switches of this
// execution plane's config, under the same names.
type IntegrationsSettings struct {
	Mlflow MlflowSettings `json:"mlflow"`
}

// MlflowSettings reports integrations.mlflow.enabled: whether this execution
// plane runs the MLflow export dispatcher. When it is off, integrations can
// be saved but nothing is exported.
type MlflowSettings struct {
	Enabled bool `json:"enabled"`
}

// Settings returns the current server capability state.
func (p *App) Settings() SystemSettings {
	var out SystemSettings
	if p == nil {
		return out
	}
	out.Runtime = p.runtimeSettings
	out.Integrations.Mlflow.Enabled = p.cfg.Integrations.Mlflow.Enabled
	return out
}
