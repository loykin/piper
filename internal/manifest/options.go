package manifest

// SpecOptions holds the settings of every kind, the same on every runtime.
type SpecOptions struct {
	Env []EnvVar `yaml:"env,omitempty" json:"env,omitempty"`
}

// StepOptions is SpecOptions for a pipeline step, which ends and so can have a
// time limit: the runtime that runs the step enforces it (directruntime on
// baremetal and docker, the Job's activeDeadlineSeconds on k8s).
type StepOptions struct {
	SpecOptions `yaml:",inline"`
	Timeout     int `yaml:"timeout,omitempty" json:"timeout,omitempty"` // seconds; 0 = unlimited
}

// EnvVar is a single environment variable. Exactly one of Value or ValueFrom must
// be set.
type EnvVar struct {
	Name      string        `yaml:"name"                json:"name"`
	Value     string        `yaml:"value,omitempty"     json:"value,omitempty"`
	ValueFrom *EnvVarSource `yaml:"valueFrom,omitempty" json:"valueFrom,omitempty"`
}

// EnvVarSource selects the source for an EnvVar value.
type EnvVarSource struct {
	CredentialRef *CredentialRef `yaml:"credentialRef,omitempty" json:"credentialRef,omitempty"`
}

// CredentialRef resolves an env var value from a project generic credential.
type CredentialRef struct {
	Name string `yaml:"name" json:"name"` // credential name
	Key  string `yaml:"key"  json:"key"`  // key within the credential's data map
}
