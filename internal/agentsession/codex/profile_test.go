package codex

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"flint/internal/agentsession"
)

// A profile only tightens the thread's approval policy and sandbox.
func TestNarrowed(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		p                        agentsession.Profile
		approval, sandbox        string
		wantApproval, wantSandbx string
	}{
		{"no profile", agentsession.Profile{}, "on-request", "workspace-write", "on-request", "workspace-write"},
		{"limits only", agentsession.Profile{MaxTurns: 3}, "on-request", "workspace-write", "on-request", "workspace-write"},
		{"read-only", agentsession.Profile{Tools: []string{"read", "commands"}}, "on-request", "workspace-write", "on-request", "read-only"},
		{"no commands", agentsession.Profile{Tools: []string{"read", "edit"}}, "on-request", "workspace-write", "untrusted", "workspace-write"},
		{"scope", agentsession.Profile{Scope: []string{"src/**"}}, "on-request", "workspace-write", "untrusted", "workspace-write"},
		{"approvals", agentsession.Profile{AutoApprove: []string{"reads"}}, "on-request", "workspace-write", "untrusted", "workspace-write"},
		{"none", agentsession.Profile{ApproveNone: true, Tools: []string{"read"}}, "never", "danger-full-access", "untrusted", "read-only"},
	} {
		a, s := narrowed(tc.p, tc.approval, tc.sandbox)
		if a != tc.wantApproval || s != tc.wantSandbx {
			t.Errorf("%s: narrowed = %q %q, want %q %q", tc.name, a, s, tc.wantApproval, tc.wantSandbx)
		}
	}
	if d := New(Options{Profile: agentsession.Profile{MaxTurns: 2}}); d.Profile().MaxTurns != 2 {
		t.Error("the driver does not report its profile")
	}
}

// thread/start and thread/resume carry the policy and sandbox the profile
// narrows them to.
func TestNarrowedThread(t *testing.T) {
	readOnly := agentsession.Profile{Agent: "reviewer", Tools: []string{agentsession.ToolSetRead}}
	scoped := agentsession.Profile{Agent: "api", Scope: []string{"src/**"}}
	for _, tt := range []struct {
		name, fixture, method string
		resume                bool
		p                     agentsession.Profile
		approval, sandbox     string
	}{
		{"start read-only", "text_two_turns.jsonl", methodThreadStart, false, readOnly, "untrusted", "read-only"},
		{"resume read-only", "resume.jsonl", methodThreadResume, true, readOnly, "untrusted", "read-only"},
		{"start scoped", "text_two_turns.jsonl", methodThreadStart, false, scoped, "untrusted", "workspace-write"},
		{"resume scoped", "resume.jsonl", methodThreadResume, true, scoped, "untrusted", "workspace-write"},
		{"limits only", "text_two_turns.jsonl", methodThreadStart, false, agentsession.Profile{MaxTurns: 3}, "on-request", "workspace-write"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, tt.fixture, nil)
			h.d.opts.Profile = tt.p
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			var err error
			if tt.resume {
				_, err = h.d.Resume(ctx, h.cwd, "thr-old", h.rec.sink)
			} else {
				_, err = h.d.Start(ctx, h.cwd, h.rec.sink)
			}
			if err != nil {
				t.Fatal(err)
			}
			params := sentParams(t, h.clientLog(t), tt.method)
			if params["approvalPolicy"] != tt.approval || params["sandbox"] != tt.sandbox {
				t.Fatalf("%s params: %v", tt.method, params)
			}
		})
	}
}

// A move's target is one of its paths: a scope and the global policy check
// where the file goes, not only where it was.
func TestMoveTargetIsChecked(t *testing.T) {
	repo, elsewhere := t.TempDir(), t.TempDir()
	var mv fileUpdateChange
	mv.Path, mv.Kind.Type, mv.Diff = "src/a.go", "update", ""
	refusing := agentsession.Profile{Agent: "api", Scope: []string{"src/**"}, OutsideScope: agentsession.OutsideRefuse}
	for _, tc := range []struct {
		name   string
		target string
		want   agentsession.Decision
	}{
		{"inside the scope", "src/b.go", agentsession.DecideAuto},
		{"out of the scope", "docs/a.go", agentsession.DecideRefuse},
		{"out of the folder", filepath.Join(elsewhere, "a.go"), agentsession.DecideRefuse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mv.Kind.MovePath = tc.target
			var call agentsession.ToolCall
			fillFileChange(&call, repo, []fileUpdateChange{mv}, false)
			want := []string{filepath.Join(repo, "src/a.go"), absPath(repo, tc.target)}
			if !slices.Equal(call.Paths, want) {
				t.Fatalf("paths = %q, want %q", call.Paths, want)
			}
			if got, _ := refusing.Decide(call, repo, nil, agentsession.DefaultPolicy()); got != tc.want {
				t.Errorf("Decide = %v, want %v", got, tc.want)
			}
		})
	}
}

// Requests that widen the sandbox for the session are edits of the granted
// roots (and the web for network access), marked as grants.
func TestGrantRequests(t *testing.T) {
	repo := t.TempDir()
	srv := filepath.VolumeName(repo) + string(filepath.Separator) + "srv" // absolute on every system
	quoted, _ := json.Marshal(srv)
	srvJSON := string(quoted[1 : len(quoted)-1])
	for _, tc := range []struct {
		name, method, params string
		kind                 string
		grants               []string
		paths                []string
	}{
		{"grant root", reqFileApproval, `{"itemId":"p1","grantRoot":"@SRV@"}`, agentsession.ToolEdit, []string{agentsession.ToolSetEdit}, []string{srv}},
		{"relative grant root", reqFileApproval, `{"itemId":"p1","grantRoot":"gen"}`, agentsession.ToolEdit, []string{agentsession.ToolSetEdit}, []string{filepath.Join(repo, "gen")}},
		{"plain file change", reqFileApproval, `{"itemId":"p1","grantRoot":null}`, agentsession.ToolEdit, nil, nil},
		{"filesystem writes", reqPermissions, `{"itemId":"p2","permissions":{"network":null,"fileSystem":{"read":null,"write":["@SRV@","out"]}}}`, agentsession.ToolEdit, []string{agentsession.ToolSetEdit}, []string{srv, filepath.Join(repo, "out")}},
		{"network and writes", reqPermissions, `{"itemId":"p2","permissions":{"network":{"enabled":true},"fileSystem":{"write":["@SRV@"]}}}`, agentsession.ToolEdit, []string{agentsession.ToolSetWeb, agentsession.ToolSetEdit}, []string{srv}},
		{"unreadable filesystem", reqPermissions, `{"itemId":"p2","permissions":{"fileSystem":"everything"}}`, agentsession.ToolEdit, []string{agentsession.ToolSetEdit}, nil},
		{"reads only", reqPermissions, `{"itemId":"p2","permissions":{"fileSystem":{"read":["@SRV@"]}}}`, agentsession.ToolOther, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := strings.ReplaceAll(tc.params, "@SRV@", srvJSON)
			got := make(chan agentsession.Event, 1)
			s := newSession(repo, func(e agentsession.Event) { got <- e })
			if tc.method == reqFileApproval {
				s.fileApproval(json.RawMessage(`1`), json.RawMessage(params))
			} else {
				s.permissionsApproval(json.RawMessage(`1`), json.RawMessage(params))
			}
			var e agentsession.Event
			select {
			case e = <-got:
			case <-time.After(3 * time.Second):
				t.Fatal("no permission request")
			}
			call := e.Permission.ToolCall
			if call.Kind != tc.kind || !slices.Equal(call.Grants, tc.grants) || !slices.Equal(call.Paths, tc.paths) {
				t.Fatalf("call = %+v", call)
			}
			if len(tc.grants) == 0 {
				return
			}
			// Never answered by itself in a narrowed chat, refused without edit tools.
			all := agentsession.Policy{AutoApproveAll: true}
			if d, _ := (agentsession.Profile{Scope: []string{"**"}}).Decide(call, repo, nil, all); d == agentsession.DecideAuto {
				t.Error("a scoped chat auto-approved a grant")
			}
			if d, _ := (agentsession.Profile{Tools: []string{agentsession.ToolSetRead}}).Decide(call, repo, nil, all); d != agentsession.DecideRefuse {
				t.Errorf("an agent without edit tools: %v", d)
			}
		})
	}
}

// A reviewer's Codex thread is read-only and asks for every command it
// does not know to be a read, whatever the user configured.
func TestNarrowedReviewer(t *testing.T) {
	a, s := narrowed(agentsession.ReviewerProfile(agentsession.Profile{}), "never", "danger-full-access")
	if a != "untrusted" || s != "read-only" {
		t.Errorf("reviewer thread = %q %q, want untrusted read-only", a, s)
	}
}
