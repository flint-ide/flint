package agentsession

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMatchScope(t *testing.T) {
	for _, tc := range []struct {
		globs []string
		rel   string
		want  bool
	}{
		{[]string{"internal/api/**"}, "internal/api/x.go", true},
		{[]string{"internal/api/**"}, "internal/api/v1/x.go", true},
		{[]string{"internal/api/**"}, "internal/apix/x.go", false},
		{[]string{"internal/api/**"}, "internal/x.go", false},
		{[]string{"internal/api"}, "internal/api/v1/x.go", true}, // a folder covers its contents
		{[]string{"docs/"}, "docs/a.md", true},
		{[]string{"*.md"}, "README.md", true},
		{[]string{"*.md"}, "docs/deep/a.md", true}, // no "/": any depth
		{[]string{"*.md"}, "docs/a.go", false},
		{[]string{"src/*.go"}, "src/a.go", true},
		{[]string{"src/*.go"}, "src/sub/a.go", false},
		{[]string{"**/*_test.go"}, "a_test.go", true},
		{[]string{"**/*_test.go"}, "x/y/a_test.go", true},
		{[]string{"src/**/gen/*.ts"}, "src/a/b/gen/x.ts", true},
		{[]string{"src/**/gen/*.ts"}, "src/gen/x.ts", true},
		{[]string{"a?.txt"}, "ab.txt", true},
		{[]string{"a?.txt"}, "abc.txt", false},
		{[]string{"Docs/**"}, "docs/a.md", false}, // by letter case
		{[]string{"x/**", "y/**"}, "y/z", true},
		{nil, "a", false},
		// A path out of the root never matches, whatever "**" would.
		{[]string{"**/*.go"}, "../../other/evil.go", false},
		{[]string{"**"}, "../x", false},
		{[]string{"src/**"}, "src/../../x", false},
	} {
		if got := MatchScope(tc.globs, tc.rel); got != tc.want {
			t.Errorf("MatchScope(%q, %q) = %v, want %v", tc.globs, tc.rel, got, tc.want)
		}
	}
}

// filepath.Rel results that leave the base folder, with either separator:
// on Windows Rel returns "..\\x".
func TestEscapes(t *testing.T) {
	for _, tc := range []struct {
		rel  string
		sep  byte
		want bool
	}{
		{"..", '/', true},
		{"../x", '/', true},
		{"../../other/evil.go", '/', true},
		{`..\x`, '\\', true},
		{`..\..\other\evil.go`, '\\', true},
		{"..", '\\', true},
		{"x", '/', false},
		{"..x", '/', false},
		{`..x\y`, '\\', false},
		{"x/../..", '/', false}, // Rel never returns this: it cleans
	} {
		if got := escapes(tc.rel, tc.sep); got != tc.want {
			t.Errorf("escapes(%q, %q) = %v, want %v", tc.rel, tc.sep, got, tc.want)
		}
	}
}

func TestCheckScopeGlob(t *testing.T) {
	for _, tc := range []struct {
		glob string
		ok   bool
	}{
		{"internal/api/**", true},
		{"*.md", true},
		{"docs/", true},
		{"**", true},
		{"", false},
		{"/etc/**", false},
		{"../x", false},
		{"a/../b", false},
		{"./a", false},
		{"a//b", false},
		{`a\b`, false},
		{"{a,b}", false},
		{"[ab]", false},
		{"a\tb", false},
		{strings.Repeat("a", MaxScopeGlob+1), false},
	} {
		if err := CheckScopeGlob(tc.glob); (err == nil) != tc.ok {
			t.Errorf("CheckScopeGlob(%q) = %v, want ok %v", tc.glob, err, tc.ok)
		}
	}
}

// Narrow never grants what the global policy does not, over every
// combination of the global flags and the profile's approvals and tools.
func TestNarrowNeverWidens(t *testing.T) {
	approvalSets := [][]string{nil, {}, {ApproveReads}, {ApproveEdits}, {ApproveCommands}, {ApproveReads, ApproveEdits, ApproveCommands}}
	toolSets := [][]string{nil, {ToolSetRead}, {ToolSetRead, ToolSetEdit}, {ToolSetRead, ToolSetCommands, ToolSetWeb}}
	for mask := 0; mask < 8; mask++ {
		g := Policy{AutoApproveEdits: mask&1 != 0, AutoApproveReads: mask&2 != 0, AutoApproveAll: mask&4 != 0}
		for _, ap := range approvalSets {
			for _, none := range []bool{false, true} {
				for _, tools := range toolSets {
					p := Profile{AutoApprove: ap, ApproveNone: none, Tools: tools}
					e := p.Narrow(g)
					if e.Reads && !(g.AutoApproveReads || g.AutoApproveAll) ||
						e.Edits && !(g.AutoApproveEdits || g.AutoApproveAll) ||
						e.Others && !g.AutoApproveAll {
						t.Errorf("Narrow(%+v) with %+v = %+v widens", g, p, e)
					}
					if none && (e.Reads || e.Edits || e.Others) {
						t.Errorf("approve none still approves: %+v", e)
					}
					if !p.Has(ToolSetEdit) && e.Edits {
						t.Errorf("an agent without edit tools gets edits approved: %+v", p)
					}
				}
			}
		}
	}
	// No profile: the global policy as it is.
	if e := (Profile{}).Narrow(Policy{AutoApproveAll: true}); e != (Effective{true, true, true}) {
		t.Errorf("zero profile narrowed: %+v", e)
	}
}

func TestProfileDecide(t *testing.T) {
	root := t.TempDir()
	extra := t.TempDir()
	outside := t.TempDir()
	for _, d := range []string{"internal/api", "docs", ".git"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A link inside the scope that points out of the folder.
	if err := os.Symlink(outside, filepath.Join(root, "internal/api/out")); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(root, "internal/api/x.go")
	out := filepath.Join(root, "main.go")
	all := Policy{AutoApproveAll: true}
	def := DefaultPolicy()
	scoped := Profile{Agent: "api", Scope: []string{"internal/api/**"}}
	refusing := Profile{Agent: "api", Scope: []string{"internal/api/**"}, OutsideScope: OutsideRefuse}
	readOnly := Profile{Agent: "reviewer", Tools: []string{ToolSetRead, ToolSetCommands}}
	srcRoot := filepath.Join(root, "internal/api")
	for _, tc := range []struct {
		name    string
		p       Profile
		global  Policy
		kind    string
		paths   []string
		folders []string
		want    Decision
		reason  string
		grants  []string
	}{
		{"no profile: default edit", Profile{}, def, ToolEdit, []string{in}, nil, DecideAuto, "", nil},
		{"no profile: command asks", Profile{}, def, ToolExecute, nil, nil, DecideAsk, "", nil},
		{"no profile: everything", Profile{}, all, ToolExecute, nil, nil, DecideAuto, "", nil},
		{"read-only: edit refused", readOnly, all, ToolEdit, []string{in}, nil, DecideRefuse, "reviewer may not edit files", nil},
		{"read-only: delete refused", readOnly, all, ToolDelete, []string{in}, nil, DecideRefuse, "reviewer may not edit files", nil},
		{"read-only: web refused", readOnly, all, ToolFetch, nil, nil, DecideRefuse, "reviewer may not use the web", nil},
		{"read-only: read auto", readOnly, def, ToolRead, []string{in}, nil, DecideAuto, "", nil},
		{"no commands: refused", Profile{Agent: "w", Tools: []string{ToolSetRead, ToolSetEdit}}, all, ToolExecute, nil, nil, DecideRefuse, "w may not run commands", nil},
		{"approve reads only: edit asks", Profile{AutoApprove: []string{ApproveReads}}, def, ToolEdit, []string{in}, nil, DecideAsk, "", nil},
		{"approve none: read asks", Profile{ApproveNone: true}, all, ToolRead, []string{in}, nil, DecideAsk, "", nil},
		{"approve commands, global default: asks", Profile{AutoApprove: []string{ApproveCommands}}, def, ToolExecute, nil, nil, DecideAsk, "", nil},
		{"approve commands, global all: auto", Profile{AutoApprove: []string{ApproveCommands}}, all, ToolExecute, nil, nil, DecideAuto, "", nil},
		{"approve edits, global asks edits", Profile{AutoApprove: []string{ApproveEdits}}, Policy{AutoApproveReads: true}, ToolEdit, []string{in}, nil, DecideAsk, "", nil},
		{"scope: inside auto", scoped, def, ToolEdit, []string{in}, nil, DecideAuto, "", nil},
		{"scope: relative inside auto", scoped, def, ToolEdit, []string{"internal/api/y.go"}, nil, DecideAuto, "", nil},
		{"scope: outside asks", scoped, all, ToolEdit, []string{out}, nil, DecideAsk, "", nil},
		{"scope: outside refused", refusing, all, ToolEdit, []string{out}, nil, DecideRefuse, "edit outside api's scope: internal/api/**", nil},
		{"scope: move with one path out", refusing, def, ToolMove, []string{in, out}, nil, DecideRefuse, "edit outside api's scope: internal/api/**", nil},
		{"scope: no paths", refusing, def, ToolEdit, nil, nil, DecideRefuse, "edit outside api's scope: internal/api/**", nil},
		{"scope: symlink out", scoped, all, ToolEdit, []string{filepath.Join(root, "internal/api/out/x")}, nil, DecideAsk, "", nil},
		{"scope: path in no root", scoped, all, ToolEdit, []string{filepath.Join(outside, "internal/api/x.go")}, nil, DecideAsk, "", nil},
		{"scope: additional folder", scoped, def, ToolEdit, []string{filepath.Join(extra, "internal/api/z.go")}, []string{extra}, DecideAuto, "", nil},
		{"scope: protected asks under all", Profile{Scope: []string{"**"}}, all, ToolEdit, []string{filepath.Join(root, ".git/config")}, nil, DecideAsk, "", nil},
		{"scope: reads not limited", scoped, def, ToolRead, []string{out}, nil, DecideAuto, "", nil},
		{"scope: commands by global", scoped, def, ToolExecute, nil, nil, DecideAsk, "", nil},
		// Codex moves carry the target as a second path (codex fillFileChange).
		{"move: target out of scope", refusing, def, ToolEdit, []string{in, out}, nil, DecideRefuse, "edit outside api's scope: internal/api/**", nil},
		{"move: target out of the folder", scoped, all, ToolEdit, []string{in, filepath.Join(outside, "x.go")}, nil, DecideAsk, "", nil},
		{"move: inside the scope", scoped, def, ToolEdit, []string{in, filepath.Join(root, "internal/api/y.go")}, nil, DecideAuto, "", nil},
		// Grants widen the sandbox for the whole session.
		{"grant: edit root without edit tools", readOnly, all, ToolEdit, []string{root}, nil, DecideRefuse, "reviewer may not widen its sandbox with edit", []string{ToolSetEdit}},
		{"grant: kind other still refused", readOnly, all, ToolOther, []string{root}, nil, DecideRefuse, "reviewer may not widen its sandbox with edit", []string{ToolSetEdit}},
		{"grant: network without web", readOnly, all, ToolFetch, nil, nil, DecideRefuse, "reviewer may not widen its sandbox with web", []string{ToolSetWeb}},
		{"grant: root outside the scope refused", refusing, all, ToolEdit, []string{root}, nil, DecideRefuse, "edit outside api's scope: internal/api/**", []string{ToolSetEdit}},
		{"grant: root in scope asks under all", scoped, all, ToolEdit, []string{srcRoot}, nil, DecideAsk, "", []string{ToolSetEdit}},
		{"grant: narrowed approvals ask under all", Profile{AutoApprove: []string{ApproveEdits, ApproveCommands}}, all, ToolEdit, []string{root}, nil, DecideAsk, "", []string{ToolSetEdit}},
		{"grant: default policy asks", Profile{MaxTurns: 3}, def, ToolEdit, []string{srcRoot}, nil, DecideAsk, "", []string{ToolSetEdit}},
		{"grant: limits only, everything", Profile{MaxTurns: 3}, all, ToolEdit, []string{srcRoot}, nil, DecideAuto, "", []string{ToolSetEdit}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call := ToolCall{Kind: tc.kind, Paths: tc.paths, Grants: tc.grants}
			got, why := tc.p.Decide(call, root, tc.folders, tc.global)
			if got != tc.want || why != tc.reason {
				t.Errorf("Decide = %v %q, want %v %q", got, why, tc.want, tc.reason)
			}
			// Never more than the global policy alone.
			if got == DecideAuto && !tc.global.autoApproves(call, root, tc.folders...) {
				t.Errorf("profile approved what the global policy asks about")
			}
		})
	}
}

type profiledFake struct {
	*fakeDriver
	p Profile
}

func (f profiledFake) Profile() Profile { return f.p }

// A request the profile refuses is rejected with its reject option and a
// line in the chat, before the reviewer path and before grants; the
// session's info carries the profile.
func TestManagerRefusesByProfile(t *testing.T) {
	for _, tc := range []struct {
		name     string
		p        Profile
		kind     string
		reviewer bool
		want     string // option answered; "" asks the user
	}{
		{"refused edit", Profile{Agent: "reviewer", Tools: []string{ToolSetRead}}, ToolEdit, false, "no"},
		{"refused before reviewer", Profile{Agent: "reviewer", Tools: []string{ToolSetRead}}, ToolEdit, true, "no"},
		{"narrowed asks", Profile{Agent: "r", ApproveNone: true}, ToolEdit, false, ""},
		{"allowed auto", Profile{Agent: "r", MaxTurns: 3}, ToolEdit, false, "yes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorder{}
			m := NewManager(rec.emit)
			fake := newFake(tc.kind, "/p/src/a.go")
			ctx := context.Background()
			if tc.reviewer {
				ctx = WithReviewer(ctx)
			}
			info, err := m.StartWith(ctx, "reviewer", "/p", profiledFake{fake, tc.p})
			if err != nil {
				t.Fatal(err)
			}
			if info.Profile == nil || info.Profile.Agent != tc.p.Agent {
				t.Fatalf("SessionInfo.Profile = %+v", info.Profile)
			}
			if err := m.Prompt(info.ID, "go", nil); err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				waitFor(t, func() bool { return contains(rec.kinds(), KindPermission) })
			} else if opt := <-fake.answered; opt != tc.want {
				t.Fatalf("answered %q, want %q", opt, tc.want)
			}
			if tc.want == "no" {
				waitFor(t, func() bool { return contains(rec.kinds(), KindError) })
				if contains(rec.kinds(), KindPermission) {
					t.Error("a refused request reached the user")
				}
			}
			close(fake.release)
			waitFor(t, func() bool { return !m.Busy(info.ID) })
		})
	}
}

// A grant is answered by the global policy only under "approve everything",
// however inside the folder its root is.
func TestPolicyGrants(t *testing.T) {
	root := t.TempDir()
	grant := ToolCall{Kind: ToolEdit, Paths: []string{filepath.Join(root, "src")}, Grants: []string{ToolSetEdit}}
	if (Policy{AutoApproveEdits: true, AutoApproveReads: true}).autoApproves(grant, root) {
		t.Error("auto-approve edits answered a grant")
	}
	if !(Policy{AutoApproveAll: true}).autoApproves(grant, root) {
		t.Error("approve everything asked about a grant")
	}
}

// A chat whose profile narrows is never offered "always allow": the option
// is taken out of the request and Respond refuses it; other chats keep it.
func TestManagerWithholdsAlwaysAllow(t *testing.T) {
	for _, tc := range []struct {
		name     string
		p        Profile
		withheld bool
	}{
		{"scope", Profile{Agent: "api", Scope: []string{"src/**"}}, true},
		{"approvals", Profile{Agent: "r", AutoApprove: []string{ApproveReads}}, true},
		{"tools", Profile{Agent: "r", Tools: []string{ToolSetRead, ToolSetEdit}}, true},
		{"limits only", Profile{Agent: "r", MaxTurns: 3}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorder{}
			m := NewManager(rec.emit)
			m.SetPolicy(Policy{}) // everything asks
			fake := newFake(ToolEdit, "/p/src/a.go")
			info, err := m.StartWith(context.Background(), "api", "/p", profiledFake{fake, tc.p})
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Prompt(info.ID, "go", nil); err != nil {
				t.Fatal(err)
			}
			var req *PermissionRequest
			waitFor(t, func() bool {
				rec.mu.Lock()
				defer rec.mu.Unlock()
				for _, e := range rec.events {
					if e.Kind == KindPermission {
						req = e.Permission
					}
				}
				return req != nil
			})
			offered := slices.ContainsFunc(req.Options, func(o PermissionOption) bool { return o.Kind == AllowAlways })
			if offered == tc.withheld {
				t.Fatalf("options %+v, withheld %v", req.Options, tc.withheld)
			}
			err = m.Respond(info.ID, "p1", "always")
			if tc.withheld {
				if err == nil {
					t.Fatal("Respond accepted a withheld option")
				}
				// Still refused on a second try; allow once still works.
				if m.Respond(info.ID, "p1", "always") == nil {
					t.Fatal("a second try was accepted")
				}
				if err := m.Respond(info.ID, "p1", "yes"); err != nil {
					t.Fatal(err)
				}
				if opt := <-fake.answered; opt != "yes" {
					t.Fatalf("answered %q", opt)
				}
			} else if err != nil || <-fake.answered != "always" {
				t.Fatalf("Respond(always) = %v", err)
			}
			close(fake.release)
			waitFor(t, func() bool { return !m.Busy(info.ID) })
		})
	}
}

// A driver without a profile gives its sessions none.
func TestManagerNoProfile(t *testing.T) {
	m := NewManager(func(Event) {})
	info, err := m.StartWith(context.Background(), "fake", "/p", newFake(""))
	if err != nil {
		t.Fatal(err)
	}
	if info.Profile != nil {
		t.Errorf("Profile = %+v", info.Profile)
	}
	if _, ok := ProfileFrom(WithProfile(context.Background(), Profile{})); ok {
		t.Error("a zero profile travels in the context")
	}
}

// What withhold remembers for a request goes when the request does: settled
// by the engine, or answered automatically (never shown, so no Respond
// comes). An open request keeps it, so Respond still refuses the option.
func TestManagerForgetsWithheldOptions(t *testing.T) {
	narrowed := Profile{Agent: "r", Tools: []string{ToolSetRead, ToolSetEdit}}
	for _, tc := range []struct {
		name   string
		policy Policy
		settle bool // the engine settles the request after it was shown
		auto   bool // answered without asking
	}{
		{"open", Policy{}, false, false},
		{"settled by the engine", Policy{}, true, false},
		{"answered automatically", Policy{AutoApproveAll: true}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorder{}
			m := NewManager(rec.emit)
			m.SetPolicy(tc.policy)
			fake := newFake(ToolEdit, "/p/src/a.go")
			info, err := m.StartWith(context.Background(), "r", "/p", profiledFake{fake, narrowed})
			if err != nil {
				t.Fatal(err)
			}
			withheld := func() int {
				m.mu.Lock()
				defer m.mu.Unlock()
				return len(m.sessions[info.ID].withheld)
			}
			if err := m.Prompt(info.ID, "go", nil); err != nil {
				t.Fatal(err)
			}
			if tc.auto {
				if opt := <-fake.answered; opt != "yes" {
					t.Fatalf("answered %q", opt)
				}
				if n := withheld(); n != 0 {
					t.Fatalf("%d withheld entries after an automatic answer", n)
				}
			} else {
				waitFor(t, func() bool { return contains(rec.kinds(), KindPermission) })
				if n := withheld(); n != 1 {
					t.Fatalf("%d withheld entries for the open request", n)
				}
				if m.Respond(info.ID, "p1", "always") == nil {
					t.Fatal("Respond accepted a withheld option")
				}
				if n := withheld(); n != 1 {
					t.Fatalf("a refused Respond dropped the entry (%d)", n)
				}
			}
			if tc.settle {
				fake.mu.Lock()
				sink := fake.sinks[info.ID]
				fake.mu.Unlock()
				sink(Event{SessionID: info.ID, Kind: KindPermissionSettled, RequestID: "p1"})
				waitFor(t, func() bool { return withheld() == 0 })
			}
			close(fake.release)
			waitFor(t, func() bool { return !m.Busy(info.ID) })
		})
	}
}
