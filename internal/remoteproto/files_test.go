package remoteproto

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestCheckPath(t *testing.T) {
	ok := []string{"", "a", "a/b.go", "dir with space/é ü.txt", "日本語/ファイル", ".github/workflows/ci.yml", "a/.gitignore", "a/.gitkeep"}
	for _, p := range ok {
		if err := CheckPath(p); err != nil {
			t.Errorf("CheckPath(%q) = %v, want ok", p, err)
		}
	}
	bad := map[string]string{
		"absolute":        "/etc/passwd",
		"parent":          "../x",
		"deep parent":     "a/../../x",
		"dot":             "a/./b",
		"empty element":   "a//b",
		"trailing slash":  "a/",
		"windows drive":   `C:\x`,
		"drive slash":     "c:/x",
		"unc":             `\\server\share`,
		"double slash":    "//server/share",
		"backslash":       `a\b`,
		"git config":      ".git/config",
		"git hooks":       "x/.GIT/hooks/pre-commit",
		"git alone":       ".Git",
		"nul":             "a\x00b",
		"control":         "a\x07b",
		"newline":         "a\nb",
		"bidi override":   "a\u202eb",
		"bidi isolate":    "a\u2066b",
		"invalid utf8":    "a\xffb",
		"long name":       strings.Repeat("a", 256),
		"too deep":        strings.Repeat("a/", 128) + "a",
		"too long":        strings.Repeat("abcdefgh/", 600),
		"lone dotdot":     "..",
		"lone dot":        ".",
		"line separator":  "a\u2028b",
		"dotdot in name?": "a/../b",
	}
	for name, p := range bad {
		if err := CheckPath(p); err == nil {
			t.Errorf("%s: CheckPath(%q) accepted", name, p)
		}
	}
	if err := CheckPath(strings.Repeat("a", 255)); err != nil {
		t.Errorf("255-byte name refused: %v", err)
	}
	if err := CheckPath(strings.TrimSuffix(strings.Repeat("a/", 128), "/")); err != nil {
		t.Errorf("128 levels refused: %v", err)
	}
}

func TestListResultDropsInvalidEntries(t *testing.T) {
	r := ListResult{Entries: []Entry{
		{Name: "ok.go", Kind: KindFile, Size: 3},
		{Name: "..", Kind: KindDir},
		{Name: "a/b", Kind: KindFile},
		{Name: "bad\x01name", Kind: KindFile},
		{Name: "weird", Kind: "socket"},
		{Name: "neg", Kind: KindFile, Size: -1},
		{Name: "link", Kind: KindOutside},
	}}
	if err := r.Check(); err != nil {
		t.Fatal(err)
	}
	if len(r.Entries) != 2 || r.Dropped != 5 {
		t.Errorf("entries %v dropped %d", r.Entries, r.Dropped)
	}
	big := ListResult{Entries: make([]Entry, MaxEntries+1)}
	if big.Check() == nil {
		t.Error("too many entries accepted")
	}
}

func TestReadResultDecode(t *testing.T) {
	good := base64.StdEncoding.EncodeToString([]byte("hello"))
	tests := []struct {
		name string
		r    ReadResult
		want string
		ok   bool
	}{
		{"plain", ReadResult{Data: good, Size: 5, Version: "sha256:" + strings.Repeat("a", 64)}, "hello", true},
		{"no version", ReadResult{Data: good, Size: 5, Truncated: true}, "hello", true},
		{"bad base64", ReadResult{Data: "!!!"}, "", false},
		{"bad version", ReadResult{Data: good, Version: "md5:xyz"}, "", false},
		{"oversized", ReadResult{Data: base64.StdEncoding.EncodeToString(make([]byte, MaxEdit+1))}, "", false},
		{"at limit", ReadResult{Data: base64.StdEncoding.EncodeToString(make([]byte, MaxEdit))}, strings.Repeat("\x00", MaxEdit), true},
		{"negative size", ReadResult{Data: good, Size: -1}, "", false},
	}
	for _, tc := range tests {
		b, err := tc.r.Decode()
		if (err == nil) != tc.ok || (tc.ok && string(b) != tc.want) {
			t.Errorf("%s: %q, %v", tc.name, b, err)
		}
	}
}

func TestWriteParamsCheck(t *testing.T) {
	v := "sha256:" + strings.Repeat("0", 64)
	enc := func(n int) string { return base64.StdEncoding.EncodeToString(make([]byte, n)) }
	tests := []struct {
		name string
		p    WriteParams
		ok   bool
	}{
		{"ok", WriteParams{Target{"/f", "a.txt"}, enc(3), v}, true},
		{"folder itself", WriteParams{Target{"/f", ""}, enc(3), v}, false},
		{"traversal", WriteParams{Target{"/f", "../a"}, enc(3), v}, false},
		{"windows", WriteParams{Target{"/f", `C:\a`}, enc(3), v}, false},
		{"git", WriteParams{Target{"/f", ".git/hooks/pre-commit"}, enc(3), v}, false},
		{"no expect", WriteParams{Target{"/f", "a"}, enc(3), ""}, false},
		{"bad expect", WriteParams{Target{"/f", "a"}, enc(3), "sha256:zz"}, false},
		{"bad data", WriteParams{Target{"/f", "a"}, "***", v}, false},
		{"too big", WriteParams{Target{"/f", "a"}, enc(MaxEdit + 1), v}, false},
		{"at limit", WriteParams{Target{"/f", "a"}, enc(MaxEdit), v}, true},
	}
	for _, tc := range tests {
		if err := tc.p.Check(); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestMatchCheck(t *testing.T) {
	tests := []struct {
		name string
		m    Match
		ok   bool
	}{
		{"ok", Match{Path: "a/b.go", Line: 3, Text: "héllo", Ranges: []Range{{1, 3}}}, true},
		{"astral range", Match{Path: "a", Line: 1, Text: "😀x", Ranges: []Range{{2, 3}}}, true},
		{"range past text", Match{Path: "a", Line: 1, Text: "abc", Ranges: []Range{{1, 4}}}, false},
		{"astral past", Match{Path: "a", Line: 1, Text: "😀", Ranges: []Range{{0, 3}}}, false},
		{"negative", Match{Path: "a", Line: 1, Text: "abc", Ranges: []Range{{-1, 1}}}, false},
		{"inverted", Match{Path: "a", Line: 1, Text: "abc", Ranges: []Range{{2, 1}}}, false},
		{"line zero", Match{Path: "a", Line: 0, Text: "abc"}, false},
		{"path traversal", Match{Path: "../a", Line: 1, Text: "abc"}, false},
		{"no path", Match{Line: 1, Text: "abc"}, false},
		{"control character", Match{Path: "a", Line: 1, Text: "a\x1bb"}, false},
		{"tab is fine", Match{Path: "a", Line: 1, Text: "a\tb"}, true},
		{"huge text", Match{Path: "a", Line: 1, Text: strings.Repeat("a", MaxMatchText+1)}, false},
	}
	for _, tc := range tests {
		if err := tc.m.Check(); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestSearchParamsCheck(t *testing.T) {
	base := SearchParams{Folder: "/f", Token: strings.Repeat("ab", 8), Query: "x"}
	with := func(f func(*SearchParams)) SearchParams { p := base; f(&p); return p }
	tests := []struct {
		name string
		p    SearchParams
		ok   bool
	}{
		{"ok", base, true},
		{"globs", with(func(p *SearchParams) { p.Include = "*.go,-x"; p.Exclude = "vendor" }), true},
		{"no token", with(func(p *SearchParams) { p.Token = "" }), false},
		{"bad token", with(func(p *SearchParams) { p.Token = "../../x" }), false},
		{"empty query", with(func(p *SearchParams) { p.Query = "  " }), false},
		{"long query", with(func(p *SearchParams) { p.Query = strings.Repeat("a", MaxQuery+1) }), false},
		{"too many results", with(func(p *SearchParams) { p.MaxResults = MaxSearchResults + 1 }), false},
		{"long globs", with(func(p *SearchParams) { p.Include = strings.Repeat("a", MaxGlobBytes+1) }), false},
		{"many globs", with(func(p *SearchParams) { p.Exclude = strings.Repeat("a,", MaxGlobs) }), false},
		{"glob control", with(func(p *SearchParams) { p.Include = "a\x00b" }), false},
	}
	for _, tc := range tests {
		if err := tc.p.Check(); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestGitChecks(t *testing.T) {
	st := GitStatus{Branch: "ma\x1bin", Head: "abc1234", Files: []GitFile{{Path: "a.go", Kind: "modified", Index: ".", Worktree: "M"}}}
	if err := st.Check(); err != nil || st.Branch != "main" {
		t.Errorf("status: %v %q", err, st.Branch)
	}
	for name, f := range map[string]GitFile{
		"traversal": {Path: "../x", Kind: "modified"},
		"git":       {Path: ".git/config", Kind: "modified"},
		"kind":      {Path: "a", Kind: "weird"},
		"orig":      {Path: "a", OrigPath: "/abs", Kind: "renamed"},
	} {
		s := GitStatus{Files: []GitFile{f}}
		if s.Check() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if (&GitStatus{Head: "not a hash"}).Check() == nil {
		t.Error("bad head accepted")
	}
	show := []struct {
		p  GitShowParams
		ok bool
	}{
		{GitShowParams{Target{"/f", "a"}, "HEAD"}, true},
		{GitShowParams{Target{"/f", "a"}, ":"}, true},
		{GitShowParams{Target{"/f", "a"}, "--output=x"}, false},
		{GitShowParams{Target{"/f", "a"}, "main"}, false},
		{GitShowParams{Target{"/f", "../a"}, "HEAD"}, false},
		{GitShowParams{Target{"/f", ""}, "HEAD"}, false},
	}
	for _, tc := range show {
		if err := tc.p.Check(); (err == nil) != tc.ok {
			t.Errorf("show %+v: %v", tc.p, err)
		}
	}
	commit := []struct {
		name string
		p    GitCommitParams
		ok   bool
	}{
		{"ok", GitCommitParams{"/f", "msg", []string{"a", "b/c"}}, true},
		{"empty msg", GitCommitParams{"/f", " ", []string{"a"}}, false},
		{"no paths", GitCommitParams{"/f", "m", nil}, false},
		{"dotdot", GitCommitParams{"/f", "m", []string{"../a"}}, false},
		{"git", GitCommitParams{"/f", "m", []string{".git/config"}}, false},
		{"flag-like is a path", GitCommitParams{"/f", "m", []string{"-x"}}, true},
		{"empty path", GitCommitParams{"/f", "m", []string{""}}, false},
		{"big msg", GitCommitParams{"/f", strings.Repeat("a", MaxCommitMessage+1), []string{"a"}}, false},
		{"many paths", GitCommitParams{"/f", "m", make([]string, MaxCommitPaths+1)}, false},
	}
	for _, tc := range commit {
		if err := tc.p.Check(); (err == nil) != tc.ok {
			t.Errorf("commit %s: %v", tc.name, err)
		}
	}
}

func TestHelloMethods(t *testing.T) {
	base := HelloResult{Protocol: Protocol, Folders: []Folder{{Path: "/f"}}}
	if base.HasFiles() {
		t.Error("an older daemon (no methods) has files")
	}
	if err := base.Check(); err != nil {
		t.Errorf("older daemon hello refused: %v", err)
	}
	partial := base
	partial.Methods = Methods[:3]
	if partial.HasFiles() {
		t.Error("a partial list has files")
	}
	full := base
	full.Methods = Methods
	if !full.HasFiles() {
		t.Error("full list lacks files")
	}
	many := base
	many.Methods = make([]string, 65)
	if many.Check() == nil {
		t.Error("65 methods accepted")
	}
}

func TestCalmText(t *testing.T) {
	for in, want := range map[string]string{
		"plain":       "plain",
		"a\tb":        "a\tb",
		"a\x1b[0mb":   "a [0mb",
		"a\rb":        "a b",
		"x\u202ey":    "x y",
		"\U000e0001z": "  z",
	} {
		if got := CalmText(in); got != want || utf16Len(got) != utf16Len(in) {
			t.Errorf("CalmText(%q) = %q", in, got)
		}
	}
}
