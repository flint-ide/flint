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
	for _, tc := range []struct {
		name   string
		req    PermissionRequest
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
		{name: "Flint review tool", req: withFlint(req(ToolRead, dir), "review_diff"), allow: true},
		{name: "every review tool", req: withFlint(req(ToolRead, dir), "review_blame"), allow: true},
		{name: "review tool classified as anything else", req: withFlint(req(ToolOther), "review_log"), reason: "review tools"},
		{name: "Flint acting tool", req: withFlint(req(ToolOther), "run_tests"), reason: "Flint's tools that read"},
		{name: "Flint tool classified as read but not one", req: withFlint(req(ToolRead, dir), "get_terminal_output"), reason: "Flint's tools that read"},
		{name: "other server's tool", req: req(ToolOther), reason: "only read files"},
		// Every command is refused, git included: a repository's
		// configuration can make git diff run a program.
		{name: "git diff", req: req(ToolExecute), reason: "runs no commands"},
		{name: "the refusal names the tools", req: req(ToolExecute), reason: "mcp__flint__review_diff"},
		{name: "edit", req: req(ToolEdit, filepath.Join(dir, "src", "a.go")), reason: "does not change files"},
		{name: "delete", req: req(ToolDelete, filepath.Join(dir, "src", "a.go")), reason: "does not change files"},
		{name: "fetch", req: req(ToolFetch), reason: "does not fetch"},
		{name: "think", req: req(ToolThink), reason: "only read files"},
		{name: "widening grant", req: withGrant(req(ToolRead, dir)), reason: "widen its sandbox"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allow, why := reviewerDecide(tc.req, dir)
			if allow != tc.allow || !strings.Contains(why, tc.reason) {
				t.Errorf("reviewerDecide = %v, %q; want %v, %q", allow, why, tc.allow, tc.reason)
			}
		})
	}
}

func req(kind string, paths ...string) PermissionRequest {
	return PermissionRequest{ID: "p1", ToolCall: ToolCall{Kind: kind, Paths: paths}}
}

func withFlint(r PermissionRequest, tool string) PermissionRequest {
	r.FlintTool = tool
	return r
}

func withGrant(r PermissionRequest) PermissionRequest {
	r.ToolCall.Grants = []string{ToolSetEdit}
	return r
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
		flint    string // a tool of Flint's server
		options  []PermissionOption
		reviewer bool
		asks     bool   // WithReviewerAsks
		want     string // the option answered; "" the user is asked
		refusal  string // part of the chat's error line
	}{
		{name: "not a reviewer: edit auto-approved", policy: DefaultPolicy(), kind: ToolEdit, path: file, want: "yes"},
		{name: "read allowed once", policy: DefaultPolicy(), kind: ToolRead, path: file, reviewer: true, want: "yes"},
		{name: "read allowed once, even when only always is offered first", policy: Policy{}, kind: ToolRead, path: file, reviewer: true, want: "yes"},
		{name: "review tool allowed once", policy: Policy{}, kind: ToolRead, path: dir, flint: "review_log", reviewer: true, want: "yes"},
		{name: "git refused", policy: Policy{AutoApproveAll: true}, kind: ToolExecute, reviewer: true, want: "no", refusal: "refused (review step): a reviewer runs no commands"},
		{name: "secret refused", policy: DefaultPolicy(), kind: ToolRead, path: filepath.Join(dir, ".env"), reviewer: true, want: "no", refusal: "secret"},
		{name: "edit refused by the profile", policy: Policy{AutoApproveAll: true}, kind: ToolEdit, path: file, reviewer: true, want: "no", refusal: "refused (review step): a reviewer does not change files"},
		{name: "fetch refused by the profile", policy: DefaultPolicy(), kind: ToolFetch, reviewer: true, want: "no", refusal: "refused (review step): a reviewer does not fetch"},
		{name: "no one-time allow: the user", policy: DefaultPolicy(), kind: ToolRead, path: file, reviewer: true,
			options: []PermissionOption{{ID: "no", Kind: RejectOnce}, {ID: "always", Kind: AllowAlways}}},
		{name: "refused without a reject option: the user", policy: DefaultPolicy(), kind: ToolExecute, reviewer: true,
			options: []PermissionOption{{ID: "yes", Kind: AllowOnce}}, refusal: "runs no commands"},
		{name: "asks: read reaches the user", policy: DefaultPolicy(), kind: ToolRead, path: file, reviewer: true, asks: true},
		{name: "asks: a command is still refused", policy: Policy{AutoApproveAll: true}, kind: ToolExecute, reviewer: true, asks: true, want: "no", refusal: "runs no commands"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorder{}
			m := NewManager(rec.emit)
			m.SetPolicy(tc.policy)
			fake := newFake(tc.kind)
			if tc.path != "" {
				fake.paths = []string{tc.path}
			}
			fake.flintTool, fake.options = tc.flint, tc.options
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
		if !strings.Contains(why, "a reviewer runs no commands") || !strings.Contains(why, "mcp__flint__review_status") {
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
	withReview := func(read ...string) []string { return append(slices.Clone(MCPReviewTools), read...) }
	for _, tc := range []struct {
		name string
		in   Profile
		want Profile
	}{
		{"none", Profile{}, Profile{Agent: "reviewer", Tools: []string{ToolSetRead}, ApproveNone: true, FlintTools: withReview(MCPReadTools...)}},
		{"a defined agent keeps its name and limits", Profile{Agent: "critic", MaxTurns: 3, DailyUSD: 2, AutoApprove: []string{ApproveEdits}, Scope: []string{"src"}},
			Profile{Agent: "critic", Tools: []string{ToolSetRead}, ApproveNone: true, FlintTools: withReview(MCPReadTools...), MaxTurns: 3, DailyUSD: 2}},
		{"commands taken away", Profile{Agent: "a", Tools: []string{ToolSetRead, ToolSetCommands, ToolSetEdit}}, Profile{Agent: "a", Tools: []string{ToolSetRead}, ApproveNone: true, FlintTools: withReview(MCPReadTools...)}},
		{"flint tools narrowed", Profile{FlintTools: []string{"get_diagnostics", "run_tests"}}, Profile{Agent: "reviewer", Tools: []string{ToolSetRead}, ApproveNone: true, FlintTools: withReview("get_diagnostics")}},
		{"no flint read tool left: the review tools", Profile{FlintTools: []string{"run_tests"}}, Profile{Agent: "reviewer", Tools: []string{ToolSetRead}, ApproveNone: true, FlintTools: withReview()}},
		{"no flint tools: the review tools", Profile{NoFlintTools: true}, Profile{Agent: "reviewer", Tools: []string{ToolSetRead}, ApproveNone: true, FlintTools: withReview()}},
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
			if got.Has(ToolSetCommands) {
				t.Error("a reviewer's engine has a shell")
			}
		})
	}
}

// unaskedFake is a driver whose engine runs commands without asking (Codex).
type unaskedFake struct{ *resumableFake }

func (unaskedFake) RunsCommandsUnasked() bool { return true }

// A reviewer chat neither starts nor resumes on an engine that runs commands
// Flint never sees, unless the user opted in; other chats are not affected.
func TestReviewerRefusesUnaskedEngine(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ctx     func() context.Context
		resume  bool
		refused bool
	}{
		{"reviewer start", func() context.Context { return WithReviewer(context.Background()) }, false, true},
		{"reviewer resume", func() context.Context { return WithReviewer(context.Background()) }, true, true},
		{"reviewer that asks the user", func() context.Context { return WithReviewerAsks(WithReviewer(context.Background())) }, false, true},
		{"reviewer, user opted in", func() context.Context { return WithUnaskedReviewer(WithReviewer(context.Background())) }, false, false},
		{"not a reviewer", context.Background, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewManager((&recorder{}).emit)
			m.Register("codex-like", unaskedFake{&resumableFake{fakeDriver: newFake("")}})
			var err error
			if tc.resume {
				_, err = m.Resume(tc.ctx(), "codex-like", t.TempDir(), "old-1")
			} else {
				_, err = m.Start(tc.ctx(), "codex-like", t.TempDir())
			}
			var re *ReviewerEngineError
			if got := errors.As(err, &re); got != tc.refused {
				t.Fatalf("err = %v, refused = %v, want %v", err, got, tc.refused)
			}
			if !tc.refused && err != nil {
				t.Fatal(err)
			}
			if tc.refused {
				msg := err.Error()
				for _, want := range []string{"codex-like", "without asking", "Claude Code", "ACP agent", `workflows.codexReview to "allow"`} {
					if !strings.Contains(msg, want) {
						t.Errorf("message %q lacks %q", msg, want)
					}
				}
				if len(m.Live()) != 0 {
					t.Error("a refused reviewer was registered")
				}
			}
		})
	}
}
