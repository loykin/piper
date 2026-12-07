package mlflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/loykin/piper/internal/credential"
)

type fakeCredentials struct {
	meta *credential.Metadata
	err  error
}

func (f fakeCredentials) ValidateMlflowCredential(context.Context, string, string) error {
	if f.err != nil {
		return f.err
	}
	if f.meta == nil {
		return credential.ErrNotFound
	}
	if f.meta.Disabled {
		return credential.ErrDisabled
	}
	if f.meta.Kind != credential.KindMlflow {
		return fmt.Errorf("%w: credential is kind %q, expected mlflow", credential.ErrInvalid, f.meta.Kind)
	}
	return nil
}

func TestIntegrationDetailReflectsDispatcherState(t *testing.T) {
	t.Parallel()
	item := &MLflowIntegration{ID: "ml-1", Enabled: true}

	disabled := NewHandler(HandlerDeps{}).integrationDetail(context.Background(), item)
	if disabled.SystemEnabled || disabled.Health != "disabled" {
		t.Fatalf("dispatcher-off detail = system_enabled %v, health %q; want false, disabled", disabled.SystemEnabled, disabled.Health)
	}

	enabled := NewHandler(HandlerDeps{DispatcherEnabled: true}).integrationDetail(context.Background(), item)
	if !enabled.SystemEnabled || enabled.Health != "healthy" {
		t.Fatalf("dispatcher-on detail = system_enabled %v, health %q; want true, healthy", enabled.SystemEnabled, enabled.Health)
	}
}

func TestValidateCredentialRef(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		meta *credential.Metadata
		err  error
	}{
		{name: "missing"},
		{name: "wrong kind", meta: &credential.Metadata{Kind: credential.KindGit}},
		{name: "disabled", meta: &credential.Metadata{Kind: credential.KindMlflow, Disabled: true}},
		{name: "repository error", err: errors.New("db unavailable")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHandler(HandlerDeps{Credentials: fakeCredentials{meta: tc.meta, err: tc.err}})
			if err := h.validateCredentialRef(context.Background(), "p", "cred"); err == nil {
				t.Fatal("validateCredentialRef() error = nil")
			}
		})
	}
	h := NewHandler(HandlerDeps{Credentials: fakeCredentials{meta: &credential.Metadata{Kind: credential.KindMlflow}}})
	if err := h.validateCredentialRef(context.Background(), "p", "cred"); err != nil {
		t.Fatalf("valid MLflow credential: %v", err)
	}
}

// The API must not offer a notebook-execution export switch: that export is
// not implemented, so the setting would be stored and shown but do nothing.
func TestIntegrationJSONHasNoNotebookExportField(t *testing.T) {
	t.Parallel()
	b, err := json.Marshal(&MLflowIntegration{ID: "ml-1", ExportPipelines: true})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["export_notebook_executions"]; ok {
		t.Fatalf("integration JSON still carries export_notebook_executions: %s", b)
	}
}
