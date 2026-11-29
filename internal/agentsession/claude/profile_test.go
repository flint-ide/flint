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

// A reviewer chat's Claude Code runs in the default permission mode whatever
// the user chose, without edit, shell and web tools, and kept out of secret files
// and .git by deny rules in the same --disallowedTools list.
func TestBuildArgsReviewer(t *testing.T) {
	opts := Options{Profile: agentsession.ReviewerProfile(agentsession.Profile{}), PermissionMode: "bypassPermissions", reviewer: true}
	args, err := buildArgs("sid", false, opts, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--permission-mode default") || strings.Contains(joined, "bypassPermissions") {
		t.Errorf("args %q do not keep the default mode", joined)
	}
	if strings.Count(joined, "--disallowedTools") != 1 {
		t.Errorf("args %q: want one --disallowedTools list", joined)
	}
	i := slices.Index(args, "--disallowedTools")
	var list []string
	for _, a := range args[i+1:] {
		if strings.HasPrefix(a, "--") {
			break
		}
		list = append(list, a)
	}
	for _, want := range []string{"Edit", "Write", "WebFetch", "Read(**/.git/**)", "Read(**/.git)", "Read(**/.env)", "Read(~/.ssh/**)"} {
		if !slices.Contains(list, want) {
			t.Errorf("--disallowedTools %q lacks %s", list, want)
		}
	}
	for _, shell := range []string{"Bash", "BashOutput", "KillShell"} {
		if !slices.Contains(list, shell) {
			t.Errorf("a reviewer has %s: it reads git through Flint's review tools only", shell)
		}
	}
	if !strings.Contains(joined, "--setting-sources user") {
		t.Error("a reviewer loads the folder's settings")
	}
}
