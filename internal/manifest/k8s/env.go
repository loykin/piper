package k8s

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/loykin/piper/internal/manifest"
)

// secretEnvPrefix starts the keys of a workload's Secret that hold env values.
const secretEnvPrefix = "env."

// EnvResolver resolves credentialRef entries into "KEY=value" strings
// (credential.Store.ResolveEnv).
type EnvResolver func(ctx context.Context, projectID string, env []manifest.EnvVar) ([]string, error)

// WorkloadEnv turns a manifest's options.env into container env. A plain value
// is written as is. A credentialRef's value goes into the returned Secret data,
// for the caller to store in secretName, and the container refers to it, so it
// is never readable in the workload object.
func WorkloadEnv(ctx context.Context, resolve EnvResolver, projectID string, env []manifest.EnvVar, secretName string) ([]corev1.EnvVar, map[string][]byte, error) {
	var vars []corev1.EnvVar
	data := map[string][]byte{}
	for _, e := range env {
		if e.ValueFrom == nil || e.ValueFrom.CredentialRef == nil {
			vars = append(vars, corev1.EnvVar{Name: e.Name, Value: e.Value})
			continue
		}
		if resolve == nil {
			return nil, nil, fmt.Errorf("env %q: no credential store", e.Name)
		}
		resolved, err := resolve(ctx, projectID, []manifest.EnvVar{e})
		if err != nil {
			return nil, nil, err
		}
		for _, entry := range resolved {
			name, value, _ := strings.Cut(entry, "=")
			data[secretEnvPrefix+name] = []byte(value)
			vars = append(vars, corev1.EnvVar{Name: name, ValueFrom: &corev1.EnvVarSource{
				SecretKeyRef: &corev1.SecretKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: secretName},
					Key:                  secretEnvPrefix + name,
				},
			}})
		}
	}
	return vars, data, nil
}

// SecretEnvValues returns the env values WorkloadEnv put into the Secret, for
// log redaction. No Secret means no values.
func SecretEnvValues(ctx context.Context, client kubernetes.Interface, namespace, name string) ([]string, error) {
	secret, err := client.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var values []string
	for key, value := range secret.Data {
		if strings.HasPrefix(key, secretEnvPrefix) && len(value) > 0 {
			values = append(values, string(value))
		}
	}
	return values, nil
}

// UpsertSecret creates the Secret or replaces the one of that name.
func UpsertSecret(ctx context.Context, client kubernetes.Interface, namespace, name string, labels map[string]string, data map[string][]byte) error {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels},
		Type:       corev1.SecretTypeOpaque,
		Data:       data,
	}
	secrets := client.CoreV1().Secrets(namespace)
	existing, err := secrets.Get(ctx, name, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		if _, err := secrets.Create(ctx, secret, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create secret %s: %w", name, err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("get secret %s: %w", name, err)
	}
	secret.ResourceVersion = existing.ResourceVersion
	if _, err := secrets.Update(ctx, secret, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update secret %s: %w", name, err)
	}
	return nil
}

// NamedContainer returns the template's container of that name, adding it when
// the template has none.
func NamedContainer(tpl *corev1.PodTemplateSpec, name string) *corev1.Container {
	for i := range tpl.Spec.Containers {
		if tpl.Spec.Containers[i].Name == name {
			return &tpl.Spec.Containers[i]
		}
	}
	tpl.Spec.Containers = append(tpl.Spec.Containers, corev1.Container{Name: name})
	return &tpl.Spec.Containers[len(tpl.Spec.Containers)-1]
}
