package claude

import (
	"slices"
	"strings"
	"testing"

	"flint/internal/agentsession"
)

// A profile's left-out tools are disallowed among Flint's own flags, after
// the user's arguments, and a narrowed profile keeps the "default"
// permission mode.
func TestBuildArgsProfile(t *testing.T) {
	for _, tc := range []struct {
		name     string
		p        agentsession.Profile
		mode     string
		disallow []string
		wantMode string
	}{
		{"no profile", agentsession.Profile{}, "acceptEdits", nil, "acceptEdits"},
		{"read-only", agentsession.Profile{Tools: []string{"read"}}, "", []string{"Edit", "Write", "MultiEdit", "NotebookEdit", "Bash", "BashOutput", "KillShell", "WebFetch", "WebSearch"}, "default"},
		{"no web", agentsession.Profile{Tools: []string{"read", "edit", "commands"}}, "", []string{"WebFetch", "WebSearch"}, "default"},
		{"scope forces default", agentsession.Profile{Scope: []string{"src/**"}}, "acceptEdits", nil, "default"},
		{"limits keep mode", agentsession.Profile{MaxTurns: 4}, "acceptEdits", nil, "acceptEdits"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args, err := buildArgs("sid", false, Options{Profile: tc.p, PermissionMode: tc.mode, ExtraArgs: []string{"--add-dir", "/tmp/x"}}, false, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(args, " ")
			if !strings.HasPrefix(joined, "--add-dir /tmp/x -p ") {
				t.Errorf("Flint's flags do not follow the user's: %q", joined)
			}
			if !strings.Contains(joined, "--permission-mode "+tc.wantMode) {
				t.Errorf("args %q lack mode %s", joined, tc.wantMode)
			}
			i := slices.Index(args, "--disallowedTools")
			if tc.disallow == nil {
				if i >= 0 {
					t.Errorf("unexpected --disallowedTools in %q", joined)
				}
				return
			}
			if i < 0 || !slices.Equal(args[i+1:i+1+len(tc.disallow)], tc.disallow) {
				t.Fatalf("args %q, want --disallowedTools %q", joined, tc.disallow)
			}
			// The variadic option ends at one of Flint's flags.
			if next := args[i+1+len(tc.disallow)]; !strings.HasPrefix(next, "--") {
				t.Errorf("--disallowedTools is followed by %q", next)
			}
		})
	}
}
