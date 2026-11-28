package agentsession

import (
	"context"
	"os"
	"path/filepath"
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
	} {
		if got := MatchScope(tc.globs, tc.rel); got != tc.want {
			t.Errorf("MatchScope(%q, %q) = %v, want %v", tc.globs, tc.rel, got, tc.want)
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
	for _, tc := range []struct {
		name    string
		p       Profile
		global  Policy
		kind    string
		paths   []string
		folders []string
		want    Decision
		reason  string
	}{
		{"no profile: default edit", Profile{}, def, ToolEdit, []string{in}, nil, DecideAuto, ""},
		{"no profile: command asks", Profile{}, def, ToolExecute, nil, nil, DecideAsk, ""},
		{"no profile: everything", Profile{}, all, ToolExecute, nil, nil, DecideAuto, ""},
		{"read-only: edit refused", readOnly, all, ToolEdit, []string{in}, nil, DecideRefuse, "reviewer may not edit files"},
		{"read-only: delete refused", readOnly, all, ToolDelete, []string{in}, nil, DecideRefuse, "reviewer may not edit files"},
		{"read-only: web refused", readOnly, all, ToolFetch, nil, nil, DecideRefuse, "reviewer may not use the web"},
		{"read-only: read auto", readOnly, def, ToolRead, []string{in}, nil, DecideAuto, ""},
		{"no commands: refused", Profile{Agent: "w", Tools: []string{ToolSetRead, ToolSetEdit}}, all, ToolExecute, nil, nil, DecideRefuse, "w may not run commands"},
		{"approve reads only: edit asks", Profile{AutoApprove: []string{ApproveReads}}, def, ToolEdit, []string{in}, nil, DecideAsk, ""},
		{"approve none: read asks", Profile{ApproveNone: true}, all, ToolRead, []string{in}, nil, DecideAsk, ""},
		{"approve commands, global default: asks", Profile{AutoApprove: []string{ApproveCommands}}, def, ToolExecute, nil, nil, DecideAsk, ""},
		{"approve commands, global all: auto", Profile{AutoApprove: []string{ApproveCommands}}, all, ToolExecute, nil, nil, DecideAuto, ""},
		{"approve edits, global asks edits", Profile{AutoApprove: []string{ApproveEdits}}, Policy{AutoApproveReads: true}, ToolEdit, []string{in}, nil, DecideAsk, ""},
		{"scope: inside auto", scoped, def, ToolEdit, []string{in}, nil, DecideAuto, ""},
		{"scope: relative inside auto", scoped, def, ToolEdit, []string{"internal/api/y.go"}, nil, DecideAuto, ""},
		{"scope: outside asks", scoped, all, ToolEdit, []string{out}, nil, DecideAsk, ""},
		{"scope: outside refused", refusing, all, ToolEdit, []string{out}, nil, DecideRefuse, "edit outside api's scope: internal/api/**"},
		{"scope: move with one path out", refusing, def, ToolMove, []string{in, out}, nil, DecideRefuse, "edit outside api's scope: internal/api/**"},
		{"scope: no paths", refusing, def, ToolEdit, nil, nil, DecideRefuse, "edit outside api's scope: internal/api/**"},
		{"scope: symlink out", scoped, all, ToolEdit, []string{filepath.Join(root, "internal/api/out/x")}, nil, DecideAsk, ""},
		{"scope: path in no root", scoped, all, ToolEdit, []string{filepath.Join(outside, "internal/api/x.go")}, nil, DecideAsk, ""},
		{"scope: additional folder", scoped, def, ToolEdit, []string{filepath.Join(extra, "internal/api/z.go")}, []string{extra}, DecideAuto, ""},
		{"scope: protected asks under all", Profile{Scope: []string{"**"}}, all, ToolEdit, []string{filepath.Join(root, ".git/config")}, nil, DecideAsk, ""},
		{"scope: reads not limited", scoped, def, ToolRead, []string{out}, nil, DecideAuto, ""},
		{"scope: commands by global", scoped, def, ToolExecute, nil, nil, DecideAsk, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, why := tc.p.Decide(ToolCall{Kind: tc.kind, Paths: tc.paths}, root, tc.folders, tc.global)
			if got != tc.want || why != tc.reason {
				t.Errorf("Decide = %v %q, want %v %q", got, why, tc.want, tc.reason)
			}
			// Never more than the global policy alone.
			if got == DecideAuto && !tc.global.autoApproves(ToolCall{Kind: tc.kind, Paths: tc.paths}, root, tc.folders...) {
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
