package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/httpfile"
)

func TestHTTPAgentReport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "sid=s3cret")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"bad token"}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	h := &HTTPAPI{app: &App{ctx: context.Background(), http: httpfile.NewClient(), roots: []string{dir}}}
	text := "GET " + srv.URL + "/me\nAuthorization: Bearer literal-123\n"
	target := httpfile.Target{Path: filepath.Join(dir, "api.http"), Text: text, Line: 1}
	if err := os.WriteFile(target.Path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	resp, err := h.Send("1", target, SendOptions{})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name       string
		text       string
		path       string // default: the saved api.http
		responseID string
		errText    string
		want       []string
		leaks      []string
		wantErr    bool
	}{
		{name: "response", text: text, responseID: resp.ID, want: []string{"GET " + srv.URL + "/me", "Authorization: [redacted]", "401 Unauthorized", "Set-Cookie: [redacted]", "bad token"}, leaks: []string{"literal-123", "s3cret"}},
		{name: "moved request", text: "### first\nGET http://other/\n\n###\n" + text, responseID: resp.ID, want: []string{"GET " + srv.URL + "/me", "Authorization: [redacted]", "401 Unauthorized"}, leaks: []string{"no longer in the file"}},
		{name: "edited request", text: "GET " + srv.URL + "/other\n", responseID: resp.ID, want: []string{"no longer in the file", "401 Unauthorized"}},
		{name: "error only", text: text, errText: "connection refused", want: []string{"GET " + srv.URL + "/me", "connection refused"}, leaks: []string{"Response:"}},
		{name: "file not open, read from disk", responseID: resp.ID, want: []string{"GET " + srv.URL + "/me", "Authorization: [redacted]", "401 Unauthorized"}, leaks: []string{"literal-123", "no longer in the file", "unavailable"}},
		{name: "no text and no file", path: filepath.Join(dir, "gone.http"), responseID: resp.ID, want: []string{"text is unavailable", "401 Unauthorized"}, leaks: []string{"no longer in the file"}},
		{name: "not a .http file", path: filepath.Join(dir, "notes.txt"), errText: "connection refused", want: []string{"text is unavailable", "connection refused"}, leaks: []string{"literal-123"}},
		{name: "no text, nothing to report", path: filepath.Join(dir, "gone.http"), wantErr: true},
		{name: "response gone", text: text, responseID: "nope", wantErr: true},
		{name: "nothing to report", text: "### empty\n", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.path
			if path == "" {
				path = target.Path
			}
			got, err := h.AgentReport(httpfile.Target{Path: path, Text: tc.text, Line: 1}, tc.responseID, tc.errText)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in:\n%s", w, got)
				}
			}
			for _, l := range tc.leaks {
				if strings.Contains(got, l) {
					t.Errorf("%q in:\n%s", l, got)
				}
			}
		})
	}
}
