package settings

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	registerTestSections(t)
	tests := []struct {
		name string
		data string
		// want is the Problem's sentence; "" means the file is valid.
		want string
		key  string
		line int
		col  int
	}{
		{name: "empty object", data: `{}`},
		{name: "null", data: `null`},
		{name: "valid values", data: `{"theme":"light","editor":{"fontSize":14},"keymap":{"nav.goToFile":"Mod+E"}}`},
		{name: "unknown keys ignored", data: `{"nope":1,"editor":{"other":true}}`},
		{name: "section value", data: `{"zzTest":{"name":"x","limit":7}}`},
		{name: "empty file", data: ``, want: "line 1, column 1: unexpected end of JSON input", line: 1, col: 1},
		{
			name: "trailing comma", data: "{\n  \"theme\": \"dark\",\n}",
			want: "line 3, column 1: invalid character '}' looking for beginning of object key string", line: 3, col: 1,
		},
		{name: "unclosed brace", data: "{\n  \"theme\": \"dark\"\n", want: "line 3, column 1: unexpected end of JSON input", line: 3, col: 1},
		{name: "comment", data: "{\n  // mine\n}", want: "line 2, column 3: invalid character '/' looking for beginning of object key string", line: 2, col: 3},
		{name: "wrong type built-in", data: `{"editor":{"fontSize":"big"}}`, want: "editor.fontSize: expected a whole number, found a string", key: "editor.fontSize"},
		{name: "wrong type nested list", data: `{"watchExclude":"x"}`, want: "watchExclude: expected a list, found a string", key: "watchExclude"},
		{name: "wrong type in section", data: `{"zzTest":{"tags":"a"}}`, want: "zzTest.tags: expected a list, found a string", key: "zzTest.tags"},
		{name: "whole section wrong type", data: `{"zzFlag":3}`, want: "zzFlag: expected true or false, found a number", key: "zzFlag"},
		{name: "not an object", data: `[]`, want: "expected an object, found a list"},
		{name: "out of range", data: `{"editor":{"fontSize":40}}`, want: "editor: font size 40 out of range 8–32", key: "editor"},
		{name: "unknown theme", data: `{"theme":"pink"}`, want: `theme: unknown theme "pink"`, key: "theme"},
		{name: "bad keymap entry", data: `{"keymap":{"x":"Mod+ +"}}`, want: `keymap: invalid shortcut "Mod+ +" for x`, key: "keymap"},
		{name: "bad custom agent", data: `{"customAgents":[{"id":"a b","command":"x"}]}`, key: "customAgents"},
		{name: "bad machine", data: `{"machines":[{"id":"m","target":"-oProxyCommand=x"}]}`, key: "machines"},
		{name: "section check", data: `{"zzTest":{"limit":99}}`, want: "zzTest: zzTest limit out of range", key: "zzTest"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse([]byte(tt.data))
			valid := tt.want == "" && tt.key == "" && tt.line == 0
			if valid {
				if err != nil {
					t.Fatalf("Parse() error = %v", err)
				}
				// The same Settings as Load's for the same bytes.
				path := filepath.Join(t.TempDir(), FileName)
				if err := os.WriteFile(path, []byte(tt.data), 0o600); err != nil {
					t.Fatal(err)
				}
				loaded, err := Load(path)
				if err != nil || !reflect.DeepEqual(got, loaded) {
					t.Errorf("Parse() = %+v\nLoad() = %+v, %v", got, loaded, err)
				}
				return
			}
			var p *Problem
			if !errors.As(err, &p) {
				t.Fatalf("Parse() error = %v (%T), want a *Problem", err, err)
			}
			if tt.want != "" && p.Error() != tt.want {
				t.Errorf("Error() = %q, want %q", p.Error(), tt.want)
			}
			if p.Key != tt.key || p.Line != tt.line || p.Column != tt.col {
				t.Errorf("Problem = %+v, want key %q at %d:%d", p, tt.key, tt.line, tt.col)
			}
			if strings.HasPrefix(p.Message, p.Key+":") && p.Key != "" {
				t.Errorf("Message %q repeats the key", p.Message)
			}
		})
	}
}

func TestValidateNamesTheKey(t *testing.T) {
	registerTestSections(t)
	tests := []struct {
		key    string
		change func(*Settings)
	}{
		{"theme", func(s *Settings) { s.Theme = "x" }},
		{"editor", func(s *Settings) { s.Editor.FontSize = 2 }},
		{"terminal", func(s *Settings) { s.Terminal.LineHeight = 9 }},
		{"defaultAgent", func(s *Settings) { s.DefaultAgent = "not an agent!" }},
		{"keymap", func(s *Settings) { s.Keymap = map[string]string{"": "Mod+E"} }},
		{"watchExclude", func(s *Settings) { s.WatchExclude = []string{"!x"} }},
		{"sessions", func(s *Settings) { s.Sessions.ReplayKiB = -1 }}, // "sessions.replayKiB"
		{"zzTest", func(s *Settings) { *s = testSec.With(*s, testSection{Limit: 0}) }},
	}
	// Every check in the table has a distinct key that is a real one.
	seen := map[string]bool{}
	for _, c := range checks {
		if seen[c.key] || !builtinKeys()[c.key] {
			t.Errorf("check key %q is repeated or not a settings.json key", c.key)
		}
		seen[c.key] = true
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			s := Default()
			tt.change(&s)
			var p *Problem
			if err := Validate(s); !errors.As(err, &p) || (p.Key != tt.key && !strings.HasPrefix(p.Key, tt.key+".")) {
				t.Fatalf("Validate() = %v, want a problem with key %q", err, tt.key)
			}
			if strings.HasPrefix(p.Message, tt.key+": ") {
				t.Errorf("Message %q repeats the key", p.Message)
			}
		})
	}
}

func TestRevision(t *testing.T) {
	a := Revision([]byte(`{"theme":"dark"}`), true)
	tests := []struct {
		name   string
		data   []byte
		exists bool
		same   bool
	}{
		{"stable", []byte(`{"theme":"dark"}`), true, true},
		{"one byte", []byte(`{"theme":"dart"}`), true, false},
		{"missing", nil, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Revision(tt.data, tt.exists)
			if (got == a) != tt.same {
				t.Errorf("Revision() = %q, same as %q: %v, want %v", got, a, got == a, tt.same)
			}
		})
	}
	if Revision(nil, false) != "" || Revision(nil, true) == "" {
		t.Error(`Revision: want "" exactly for a missing file`)
	}
}

func TestReadFileAndLoadFile(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name    string
		data    *string
		problem bool
		font    int
	}{
		{name: "missing", font: 13},
		{name: "valid", data: ptr(`{"editor":{"fontSize":15}}`), font: 15},
		// Forgiving at startup: the other values are used, the problem is reported.
		{name: "invalid value", data: ptr(`{"editor":{"fontSize":15},"theme":"pink"}`), problem: true, font: 15},
		{name: "malformed", data: ptr(`{"editor":`), problem: true, font: 13},
		{name: "too large", data: ptr(`{"x":"` + strings.Repeat("a", MaxFileSize) + `"}`), problem: true, font: 13},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(dir, tt.name+".json")
			if tt.data != nil {
				if err := os.WriteFile(path, []byte(*tt.data), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s, rev, problem := LoadFile(path)
			if (problem != nil) != tt.problem {
				t.Errorf("problem = %v, want %v", problem, tt.problem)
			}
			if s.Editor.FontSize != tt.font {
				t.Errorf("font size = %d, want %d", s.Editor.FontSize, tt.font)
			}
			if (rev == "") != (tt.data == nil || tt.name == "too large") {
				t.Errorf("revision = %q", rev)
			}
		})
	}
}

func TestSaveRevMatchesTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	_, rev, err := SaveRev(path, Default())
	if err != nil {
		t.Fatal(err)
	}
	if _, onDisk, err := ReadFile(path); err != nil || onDisk != rev {
		t.Errorf("file revision = %q, %v; SaveRev said %q", onDisk, err, rev)
	}
}

// A symlinked settings.json (dotfiles) is written through: the link stays a
// link and the target gets the values; a dangling link or a plain file is
// replaced as before.
func TestSaveRevFollowsSymlink(t *testing.T) {
	tests := []struct {
		name     string
		target   bool // the link points to an existing file
		link     bool // settings.json is a link at all
		wantLink bool // still a link afterwards
	}{
		{"plain file", false, false, false},
		{"symlink", true, true, true},
		{"dangling symlink", false, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, dots := t.TempDir(), t.TempDir()
			path, target := filepath.Join(dir, FileName), filepath.Join(dots, "flint.json")
			if tt.target {
				if err := os.WriteFile(target, []byte(`{}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tt.link {
				if err := os.Symlink(target, path); err != nil {
					t.Skipf("no symlinks: %v", err)
				}
			}
			s := Default()
			s.Theme = ThemeLight
			_, rev, err := SaveRev(path, s)
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if isLink := info.Mode()&os.ModeSymlink != 0; isLink != tt.wantLink {
				t.Errorf("settings.json is a link = %v, want %v", isLink, tt.wantLink)
			}
			if _, onDisk, err := ReadFile(path); err != nil || onDisk != rev {
				t.Errorf("file revision = %q, %v; SaveRev said %q", onDisk, err, rev)
			}
			if tt.wantLink {
				if data, err := os.ReadFile(target); err != nil || !strings.Contains(string(data), ThemeLight) {
					t.Errorf("target = %q, %v; want the saved values", data, err)
				}
				if entries, _ := os.ReadDir(dir); len(entries) != 1 {
					t.Errorf("config directory has %d entries, want only the link", len(entries))
				}
			}
		})
	}
}

func TestPending(t *testing.T) {
	start := Default()
	tests := []struct {
		name   string
		change func(*Settings)
		want   []string
	}{
		{"unchanged", func(*Settings) {}, nil},
		{"live value", func(s *Settings) { s.Theme = ThemeLight }, nil},
		{"background", func(s *Settings) { s.Sessions.Background = !s.Sessions.Background }, []string{"sessions.background"}},
		{"watch excludes", func(s *Settings) { s.WatchExclude = []string{"dist"} }, []string{"watchExclude"}},
		{"both", func(s *Settings) {
			s.Sessions.Background = !s.Sessions.Background
			s.WatchExclude = nil
		}, []string{"sessions.background", "watchExclude"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := start.Clone()
			tt.change(&now)
			var got []string
			for _, k := range Pending(start, now) {
				got = append(got, k.Key)
				if k.When == "" {
					t.Errorf("%s has no When", k.Key)
				}
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Pending() = %v, want %v", got, tt.want)
			}
		})
	}
}

func ptr(s string) *string { return &s }
