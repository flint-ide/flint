package redact

import (
	"strings"
	"testing"
)

func TestForAgent(t *testing.T) {
	for _, tc := range []struct {
		name, path, text string
		want             string
		secret           bool
	}{
		{"secret file", "/p/.env", "API_KEY=abc", "", true},
		{"key file", "certs/tls.key", "anything", "", true},
		{"ordinary file", "/p/config.go", `token := "ghp_0123456789abcdefghijklmnopqrstuvwxyzAB"`, `token := "[github token]"`, false},
		{"no path", "", "Authorization: Bearer abcdefgh12345", "Authorization: [redacted] [redacted]", false},
		{"plain text", "", "plain()", "plain()", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, secret := ForAgent(tc.path, tc.text)
			if got != tc.want || secret != tc.secret {
				t.Errorf("ForAgent(%q, %q) = %q, %v; want %q, %v", tc.path, tc.text, got, secret, tc.want, tc.secret)
			}
		})
	}
}

// Text redacted once (a CI report) is redacted again by askAgent: a second
// pass must leave the labels the first one wrote alone.
func TestStringIdempotent(t *testing.T) {
	for _, in := range []string{
		"key AKIAIOSFODNN7EXAMPLE",
		"token ghp_abcdefghijklmnopqrstuvwxyz0123456789",
		"token=ghp_abcdefghijklmnopqrstuvwxyz0123456789",
		"Authorization: Bearer abc.def.ghi-123456",
		"curl -H 'Authorization: Basic dXNlcjpwYXNzd29yZA=='",
		`{"password": "hunter2", "api_key":"k-123"}`,
		"DB_PASSWORD=hunter2",
		"postgres://admin:s3cret@db.internal:5432/app",
		"https://x.test/cb?access_token=abc123456&x=1",
		"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjMifQ.SflKxwRJSMeKKF2QT4fwpM",
		"xoxb-1234567890-abcdefghij sk-abcdefghijklmnopqrstuvwxyz",
		"-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----",
		"token: string",
		"[github token] Bearer [redacted] token=[redacted]",
	} {
		once := String(in)
		if twice := String(once); twice != once {
			t.Errorf("String not idempotent for %q:\nonce  %q\ntwice %q", in, once, twice)
		}
		if strings.Contains(once, "hunter2") || strings.Contains(once, "s3cret") {
			t.Errorf("String(%q) = %q", in, once)
		}
	}
}
