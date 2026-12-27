package redact

import "testing"

func TestString(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "password_colon",
			input: "password: supersecret",
			want:  "password=[REDACTED]",
		},
		{
			name:  "token_equals",
			input: "token=abc123xyz",
			want:  "token=[REDACTED]",
		},
		{
			name:  "api_key_dash",
			input: "api-key=mykey",
			want:  "api-key=[REDACTED]",
		},
		{
			name:  "aws_access_key",
			input: "AKIAIOSFODNN7EXAMPLE",
			want:  "[REDACTED_AWS_ACCESS_KEY]",
		},
		{
			name:  "no_sensitive_data",
			input: "hello world",
			want:  "hello world",
		},
		{
			name:  "empty_string",
			input: "",
			want:  "",
		},
		{
			name:  "secret_in_yaml",
			input: "secret: my-db-password",
			want:  "secret=[REDACTED]",
		},
		{
			name:  "access_key_underscore",
			input: "access_key=KEYVALUE",
			want:  "access_key=[REDACTED]",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := String(tc.input)
			if got != tc.want {
				t.Errorf("String(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestValues(t *testing.T) {
	got := Values("secret is plain-token-123 and token=abc123", []string{"plain-token-123", "abc123"})
	want := "secret is [REDACTED] and token=[REDACTED]"
	if got != want {
		t.Fatalf("Values() = %q, want %q", got, want)
	}
}

func TestValuesIgnoresShortValues(t *testing.T) {
	got := Values("id 123 should remain", []string{"123"})
	if got != "id 123 should remain" {
		t.Fatalf("Values() = %q", got)
	}
}

func TestValuesFromEnv(t *testing.T) {
	got := ValuesFromEnv([]string{"A=one", "NO_VALUE", "B=two=still-value"})
	if len(got) != 2 || got[0] != "one" || got[1] != "two=still-value" {
		t.Fatalf("ValuesFromEnv() = %#v", got)
	}
}
