package agentsession

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// reviewerDir is a worktree with a file, a .git folder, a secret file and a
// link that leaves it.
func reviewerDir(t *testing.T) (dir, outside string) {
	t.Helper()
	root := t.TempDir()
	dir, outside = filepath.Join(root, "wt"), filepath.Join(root, "outside")
	for _, d := range []string{filepath.Join(dir, "src"), filepath.Join(dir, ".git"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(dir, "src", "a.go"), filepath.Join(dir, ".env"), filepath.Join(outside, "x")} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, ".git"), filepath.Join(dir, "g")); err != nil {
		t.Fatal(err)
	}
	return dir, outside
}

func TestReviewerDecide(t *testing.T) {
	dir, outside := reviewerDir(t)
	noRisk := func(context.Context, string) (GitRisks, error) { return GitRisks{}, nil }
	for _, tc := range []struct {
		name   string
		req    PermissionRequest
		risks  ReviewGitRisks
		allow  bool
		reason string // a part of the reason
	}{
		{name: "read inside", req: req(ToolRead, filepath.Join(dir, "src", "a.go")), allow: true},
		{name: "relative read inside", req: req(ToolRead, "src/a.go"), allow: true},
		{name: "search the folder", req: req(ToolSearch, dir), allow: true},
		{name: "read without a path", req: req(ToolRead), reason: "say which file"},
		{name: "read outside", req: req(ToolRead, filepath.Join(outside, "x")), reason: "inside its own folder"},
		{name: "read through a link that leaves", req: req(ToolRead, filepath.Join(dir, "out", "x")), reason: "inside its own folder"},
		{name: "read in .git", req: req(ToolRead, filepath.Join(dir, ".git", "config")), reason: "git's own files"},
		{name: "read .GIT", req: req(ToolSearch, filepath.Join(dir, ".GIT")), reason: "git's own files"},
		{name: "read nested .git", req: req(ToolRead, filepath.Join(dir, "vendor", "x", ".git", "HEAD")), reason: "git's own files"},
		{name: "read through a link into .git", req: req(ToolRead, filepath.Join(dir, "g", "config")), reason: "git's own files"},
		{name: "read a secret", req: req(ToolRead, filepath.Join(dir, ".env")), reason: "secret"},
		{name: "one of two paths outside", req: req(ToolRead, filepath.Join(dir, "src", "a.go"), "/etc/passwd"), reason: "inside its own folder"},
		{name: "Flint read tool", req: withFlint(req(ToolRead, dir), "get_diagnostics"), allow: true},
		{name: "Flint acting tool", req: withFlint(req(ToolOther), "run_tests"), reason: "Flint's tools that read"},
		{name: "Flint tool classified as read but not one", req: withFlint(req(ToolRead, dir), "get_terminal_output"), reason: "Flint's tools that read"},
		{name: "other server's tool", req: req(ToolOther), reason: "only read files"},
		{name: "git diff", req: cmd("git diff --stat"), risks: noRisk, allow: true},
		{name: "git in a folder inside", req: cmdIn("git status", filepath.Join(dir, "src")), risks: noRisk, allow: true},
		{name: "git in a folder outside", req: cmdIn("git status", outside), risks: noRisk, reason: "its own folder"},
		{name: "pipe", req: cmd("git diff | head"), risks: noRisk, reason: "as one command without pipes"},
		{name: "another command", req: cmd("go test ./..."), risks: noRisk, reason: "is not git"},
		{name: "command without text", req: cmd(""), risks: noRisk, reason: "empty command"},
		{name: "no risk reader", req: cmd("git diff"), reason: "could not read git's configuration"},
		{name: "risk reader fails", req: cmd("git diff"), risks: func(context.Context, string) (GitRisks, error) { return GitRisks{}, errors.New("boom") }, reason: "boom"},
		{name: "textconv needs both flags", req: cmd("git diff --no-ext-diff"), risks: risky(GitRisks{Program: "diff.img.textconv"}), reason: "add --no-ext-diff --no-textconv"},
		{name: "textconv with both flags", req: cmd("git log -p --no-ext-diff --no-textconv"), risks: risky(GitRisks{Program: "diff.img.textconv"}), allow: true},
		{name: "blame with textconv", req: cmd("git blame src/a.go"), risks: risky(GitRisks{Program: "diff.img.textconv"}), reason: "add --no-textconv"},
		{name: "blame with --no-textconv", req: cmd("git blame --no-textconv src/a.go"), risks: risky(GitRisks{Program: "diff.img.textconv"}), allow: true},
		{name: "status ignores textconv", req: cmd("git status"), risks: risky(GitRisks{Program: "diff.external"}), allow: true},
		{name: "show signature", req: cmd("git show HEAD"), risks: risky(GitRisks{ShowSignature: true}), reason: "--no-show-signature"},
		{name: "show signature off by flag", req: cmd("git show --no-show-signature HEAD"), risks: risky(GitRisks{ShowSignature: true}), allow: true},
		{name: "fsmonitor refuses status", req: cmd("git status"), risks: risky(GitRisks{FSMonitor: true}), reason: "core.fsmonitor"},
		{name: "fsmonitor leaves diff", req: cmd("git -P diff HEAD"), risks: risky(GitRisks{FSMonitor: true}), allow: true},
		{name: "edit", req: req(ToolEdit, filepath.Join(dir, "src", "a.go")), reason: "does not change files"},
		{name: "delete", req: req(ToolDelete, filepath.Join(dir, "src", "a.go")), reason: "does not change files"},
		{name: "fetch", req: req(ToolFetch), reason: "does not fetch"},
		{name: "think", req: req(ToolThink), reason: "only read files"},
		{name: "widening grant", req: withGrant(req(ToolRead, dir)), reason: "widen its sandbox"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allow, why := reviewerDecide(context.Background(), tc.req, dir, tc.risks)
			if allow != tc.allow || !strings.Contains(why, tc.reason) {
				t.Errorf("reviewerDecide = %v, %q; want %v, %q", allow, why, tc.allow, tc.reason)
			}
		})
	}
}

func req(kind string, paths ...string) PermissionRequest {
	return PermissionRequest{ID: "p1", ToolCall: ToolCall{Kind: kind, Paths: paths}}
}

func cmd(shell string) PermissionRequest {
	r := req(ToolExecute)
	r.ToolCall.Shell = shell
	return r
}

func cmdIn(shell, dir string) PermissionRequest {
	r := cmd(shell)
	r.ToolCall.Dir = dir
	return r
}

func withFlint(r PermissionRequest, tool string) PermissionRequest {
	r.FlintTool = tool
	return r
}

func withGrant(r PermissionRequest) PermissionRequest {
	r.ToolCall.Grants = []string{ToolSetEdit}
	return r
}

func risky(r GitRisks) ReviewGitRisks {
	return func(context.Context, string) (GitRisks, error) { return r, nil }
}

// refuser is a fake driver that also refuses with a reason.
type refuser struct {
	*fakeDriver
	reasons chan string
}

func (r *refuser) Refuse(_, _, reason string) error {
	r.reasons <- reason
	return nil
}

// A reviewer chat's requests are answered by the reviewer policy: allowed
// once or refused, and none reaches the user, whatever the global policy
// says; with WithReviewerAsks the user answers every one, as before.
func TestReviewerChatPolicy(t *testing.T) {
	dir, _ := reviewerDir(t)
	file := filepath.Join(dir, "src", "a.go")
	for _, tc := range []struct {
		name     string
		policy   Policy
		kind     string
		path     string
		shell    string
		options  []PermissionOption
		reviewer bool
		asks     bool   // WithReviewerAsks
		want     string // the option answered; "" the user is asked
		refusal  string // part of the chat's error line
	}{
		{name: "not a reviewer: edit auto-approved", policy: DefaultPolicy(), kind: ToolEdit, path: file, want: "yes"},
		{name: "read allowed once", policy: DefaultPolicy(), kind: ToolRead, path: file, reviewer: true, want: "yes"},
		{name: "read allowed once, even when only always is offered first", policy: Policy{}, kind: ToolRead, path: file, reviewer: true, want: "yes"},
		{name: "git allowed once", policy: Policy{}, kind: ToolExecute, shell: "git log --oneline -5", reviewer: true, want: "yes"},
		{name: "git refused", policy: Policy{AutoApproveAll: true}, kind: ToolExecute, shell: "git push", reviewer: true, want: "no", refusal: "refused (review step): a reviewer runs only git"},
		{name: "secret refused", policy: DefaultPolicy(), kind: ToolRead, path: filepath.Join(dir, ".env"), reviewer: true, want: "no", refusal: "secret"},
		{name: "edit refused by the profile", policy: Policy{AutoApproveAll: true}, kind: ToolEdit, path: file, reviewer: true, want: "no", refusal: "refused: reviewer may not edit files"},
		{name: "fetch refused by the profile", policy: DefaultPolicy(), kind: ToolFetch, reviewer: true, want: "no", refusal: "may not use the web"},
		{name: "no one-time allow: the user", policy: DefaultPolicy(), kind: ToolRead, path: file, reviewer: true,
			options: []PermissionOption{{ID: "no", Kind: RejectOnce}, {ID: "always", Kind: AllowAlways}}},
		{name: "refused without a reject option: the user", policy: DefaultPolicy(), kind: ToolExecute, shell: "make", reviewer: true,
			options: []PermissionOption{{ID: "yes", Kind: AllowOnce}}, refusal: "is not git"},
		{name: "asks: read reaches the user", policy: DefaultPolicy(), kind: ToolRead, path: file, reviewer: true, asks: true},
		{name: "asks: command reaches the user", policy: Policy{AutoApproveAll: true}, kind: ToolExecute, shell: "git diff", reviewer: true, asks: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorder{}
			m := NewManager(rec.emit)
			m.SetPolicy(tc.policy)
			m.SetReviewGit(risky(GitRisks{}))
			fake := newFake(tc.kind)
			if tc.path != "" {
				fake.paths = []string{tc.path}
			}
			fake.shell, fake.options = tc.shell, tc.options
			m.Register("fake", fake)
			ctx := context.Background()
			if tc.reviewer {
				ctx = WithReviewer(ctx)
			}
			if tc.asks {
				ctx = WithReviewerAsks(ctx)
			}
			info, err := m.Start(ctx, "fake", dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Prompt(info.ID, "review", nil); err != nil {
				t.Fatal(err)
			}
			if tc.want != "" {
				select {
				case opt := <-fake.answered:
					if opt != tc.want {
						t.Errorf("answered %q, want %q", opt, tc.want)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("not answered")
				}
				if contains(rec.kinds(), KindPermission) {
					t.Error("the request was shown to the user")
				}
			} else {
				waitFor(t, func() bool { return contains(rec.kinds(), KindPermission) })
				if len(m.Questions()) != 1 {
					t.Errorf("questions = %+v, want the request", m.Questions())
				}
				select {
				case opt := <-fake.answered:
					t.Fatalf("answered %q without the user", opt)
				default:
				}
			}
			if tc.refusal != "" {
				waitFor(t, func() bool {
					return slices.ContainsFunc(rec.texts(KindError), func(s string) bool { return strings.Contains(s, tc.refusal) })
				})
			}
			close(fake.release)
			waitFor(t, func() bool { return !m.Busy(info.ID) })
			if len(m.Questions()) != 0 {
				t.Errorf("questions after the turn = %+v", m.Questions())
			}
		})
	}
	if Reviewer(context.Background()) || !Reviewer(WithReviewer(context.Background())) {
		t.Error("Reviewer does not read WithReviewer's mark")
	}
	if ReviewerAsks(WithReviewer(context.Background())) || !ReviewerAsks(WithReviewerAsks(context.Background())) {
		t.Error("ReviewerAsks does not read WithReviewerAsks's mark")
	}
}

// A driver that is a Refuser gets the reason instead of a plain reject.
func TestReviewerRefusalReachesTheAgent(t *testing.T) {
	dir, _ := reviewerDir(t)
	m := NewManager((&recorder{}).emit)
	fake := &refuser{fakeDriver: newFake(ToolExecute), reasons: make(chan string, 1)}
	fake.shell = "npm install left-pad"
	m.Register("fake", fake)
	info, err := m.Start(WithReviewer(context.Background()), "fake", dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Prompt(info.ID, "review", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case why := <-fake.reasons:
		if !strings.Contains(why, "a reviewer runs only git diff, log, show, status and blame") {
			t.Errorf("reason = %q", why)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("not refused")
	}
	close(fake.release)
	waitFor(t, func() bool { return !m.Busy(info.ID) })
}

// A reviewer chat runs under ReviewerProfile, shown on its SessionInfo.
func TestReviewerChatProfile(t *testing.T) {
	m := NewManager((&recorder{}).emit)
	m.Register("fake", newFake(""))
	info, err := m.Start(WithReviewer(context.Background()), "fake", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if info.Profile == nil || info.Profile.Agent != "reviewer" || !info.Profile.ApproveNone || info.Profile.Has(ToolSetEdit) {
		t.Errorf("profile = %+v", info.Profile)
	}
}

func TestReviewerProfile(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   Profile
		want Profile
	}{
		{"none", Profile{}, Profile{Agent: "reviewer", Tools: []string{ToolSetRead, ToolSetCommands}, ApproveNone: true, FlintTools: MCPReadTools}},
		{"a defined agent keeps its name and limits", Profile{Agent: "critic", MaxTurns: 3, DailyUSD: 2, AutoApprove: []string{ApproveEdits}, Scope: []string{"src"}},
			Profile{Agent: "critic", Tools: []string{ToolSetRead, ToolSetCommands}, ApproveNone: true, FlintTools: MCPReadTools, MaxTurns: 3, DailyUSD: 2}},
		{"no commands stays without", Profile{Agent: "a", Tools: []string{ToolSetRead}}, Profile{Agent: "a", Tools: []string{ToolSetRead}, ApproveNone: true, FlintTools: MCPReadTools}},
		{"flint tools narrowed", Profile{FlintTools: []string{"get_diagnostics", "run_tests"}}, Profile{Agent: "reviewer", Tools: []string{ToolSetRead, ToolSetCommands}, ApproveNone: true, FlintTools: []string{"get_diagnostics"}}},
		{"no flint read tool left", Profile{FlintTools: []string{"run_tests"}}, Profile{Agent: "reviewer", Tools: []string{ToolSetRead, ToolSetCommands}, ApproveNone: true, NoFlintTools: true}},
		{"no flint tools stays", Profile{NoFlintTools: true}, Profile{Agent: "reviewer", Tools: []string{ToolSetRead, ToolSetCommands}, ApproveNone: true, NoFlintTools: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ReviewerProfile(tc.in)
			if got.Agent != tc.want.Agent || !slices.Equal(got.Tools, tc.want.Tools) || got.ApproveNone != tc.want.ApproveNone ||
				got.AutoApprove != nil || got.Scope != nil || !slices.Equal(got.FlintTools, tc.want.FlintTools) ||
				got.NoFlintTools != tc.want.NoFlintTools || got.MaxTurns != tc.want.MaxTurns || got.DailyUSD != tc.want.DailyUSD {
				t.Errorf("ReviewerProfile = %+v, want %+v", got, tc.want)
			}
			if !got.NarrowsApproval() || !got.KeepsAsking() {
				t.Error("a reviewer's profile must keep the engine asking")
			}
		})
	}
}
