package settings

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func elixir() CustomLanguageServer {
	return CustomLanguageServer{Language: "elixir", Label: "Elixir", Extensions: []string{".ex", ".exs"}, Filenames: []string{"mix.lock"}, Command: "elixir-ls"}
}

func TestCheckCustomLanguageServer(t *testing.T) {
	with := func(f func(*CustomLanguageServer)) CustomLanguageServer {
		c := elixir()
		f(&c)
		return c
	}
	tests := []struct {
		name string
		c    CustomLanguageServer
		want string // error substring; "" means valid
	}{
		{"valid", elixir(), ""},
		{"absolute command", with(func(c *CustomLanguageServer) { c.Command = "/opt/els/bin/els" }), ""},
		{"mixed-case extension", with(func(c *CustomLanguageServer) { c.Extensions = []string{".Ex"} }), ""},
		{"only a file name", with(func(c *CustomLanguageServer) { c.Extensions = nil }), ""},
		{"arguments", with(func(c *CustomLanguageServer) { c.Args = []string{"--stdio"} }), ""},
		{"languageId", with(func(c *CustomLanguageServer) { c.LanguageID = "c++" }), ""},
		{"empty id", with(func(c *CustomLanguageServer) { c.Language = "" }), "language is empty"},
		{"uppercase id", with(func(c *CustomLanguageServer) { c.Language = "Elixir" }), "lowercase"},
		{"id with space", with(func(c *CustomLanguageServer) { c.Language = "my lang" }), "lowercase"},
		{"id too long", with(func(c *CustomLanguageServer) { c.Language = strings.Repeat("a", 33) }), "at most"},
		{"label too long", with(func(c *CustomLanguageServer) { c.Label = strings.Repeat("a", 65) }), "name longer"},
		{"label newline", with(func(c *CustomLanguageServer) { c.Label = "a\nb" }), "invalid name"},
		{"label padded", with(func(c *CustomLanguageServer) { c.Label = " Elixir" }), "invalid name"},
		{"bad languageId", with(func(c *CustomLanguageServer) { c.LanguageID = "Elixir!" }), "languageId"},
		{"no file types", with(func(c *CustomLanguageServer) { c.Extensions, c.Filenames = nil, nil }), "at least one"},
		{"too many file types", with(func(c *CustomLanguageServer) {
			c.Extensions = nil
			for i := range 33 {
				c.Extensions = append(c.Extensions, "."+strings.Repeat("a", i%5+1)+string(rune('a'+i%26)))
			}
		}), "too many file types"},
		{"extension without dot", with(func(c *CustomLanguageServer) { c.Extensions = []string{"ex"} }), "extension"},
		{"extension with slash", with(func(c *CustomLanguageServer) { c.Extensions = []string{".a/b"} }), "extension"},
		{"bare dot", with(func(c *CustomLanguageServer) { c.Extensions = []string{"."} }), "extension"},
		{"extension too long", with(func(c *CustomLanguageServer) { c.Extensions = []string{"." + strings.Repeat("a", 17)} }), "extension"},
		{"file name with slash", with(func(c *CustomLanguageServer) { c.Filenames = []string{"a/b"} }), "file name"},
		{"file name ..", with(func(c *CustomLanguageServer) { c.Filenames = []string{".."} }), "file name"},
		{"empty file name", with(func(c *CustomLanguageServer) { c.Filenames = []string{""} }), "file name"},
		{"empty command", with(func(c *CustomLanguageServer) { c.Command = "" }), "command is empty"},
		{"flag as command", with(func(c *CustomLanguageServer) { c.Command = "-x" }), "may not start with -"},
		{"relative path", with(func(c *CustomLanguageServer) { c.Command = "bin/els" }), "must be absolute"},
		{"dot-relative path", with(func(c *CustomLanguageServer) { c.Command = "./els" }), "must be absolute"},
		{"command newline", with(func(c *CustomLanguageServer) { c.Command = "els\nrm" }), "invalid path"},
		{"command padded", with(func(c *CustomLanguageServer) { c.Command = " els" }), "invalid path"},
		{"command with arguments", with(func(c *CustomLanguageServer) { c.Command = "els --stdio" }), ""}, // one program name; never split or run by a shell
		{"empty argument", with(func(c *CustomLanguageServer) { c.Args = []string{""} }), "empty argument"},
		{"multi-line argument", with(func(c *CustomLanguageServer) { c.Args = []string{"a\nb"} }), "newline"},
		{"too many arguments", with(func(c *CustomLanguageServer) { c.Args = slices.Repeat([]string{"-v"}, 33) }), "too many arguments"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckCustomLanguageServer(tt.c)
			if tt.want == "" {
				if err != nil {
					t.Errorf("error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestValidateCustomLanguageServers(t *testing.T) {
	many := make([]CustomLanguageServer, MaxCustomLanguageServers+1)
	for i := range many {
		many[i] = CustomLanguageServer{Language: "l" + strings.Repeat("x", i), Extensions: []string{"." + strings.Repeat("e", i+1)}, Command: "x"}
	}
	other := func(ext string) CustomLanguageServer {
		return CustomLanguageServer{Language: "other", Extensions: []string{ext}, Command: "x"}
	}
	tests := []struct {
		name string
		list []CustomLanguageServer
		want string
	}{
		{"none", nil, ""},
		{"one", []CustomLanguageServer{elixir()}, ""},
		{"max", many[:MaxCustomLanguageServers], ""},
		{"too many", many, "too many custom language servers"},
		{"repeated id", []CustomLanguageServer{elixir(), elixir()}, "used twice"},
		{"repeated extension", []CustomLanguageServer{elixir(), other(".exs")}, ".exs is used by two"},
		{"repeated extension, other case", []CustomLanguageServer{elixir(), other(".EX")}, ".EX is used by two"},
		{"repeated file name", []CustomLanguageServer{elixir(), {Language: "other", Filenames: []string{"mix.lock"}, Command: "x"}}, "mix.lock is used by two"},
		{"same name as another's extension is fine", []CustomLanguageServer{elixir(), {Language: "other", Filenames: []string{"ex"}, Command: "x"}}, ""},
		{"empty id", []CustomLanguageServer{{Extensions: []string{".x"}, Command: "x"}}, "language"},
		{"broken entry", []CustomLanguageServer{{Language: "a", Extensions: []string{".a"}, Command: "-x"}}, "may not start with -"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := Default()
			s.CustomLanguageServers = tt.list
			err := Validate(s)
			if tt.want == "" {
				if err != nil {
					t.Errorf("Validate() error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestInvalidCustomLanguageServerIsReportedWithItsKey(t *testing.T) {
	_, err := Parse([]byte(`{"customLanguageServers":[{"language":"a","extensions":[".a"],"command":"bin/x"}]}`))
	var p *Problem
	if !errors.As(err, &p) || p.Key != "customLanguageServers" || !strings.Contains(p.Message, "must be absolute") {
		t.Fatalf("Parse() error = %v, want a Problem for customLanguageServers", err)
	}
}

func TestNormalizeCustomLanguageServers(t *testing.T) {
	broken := CustomLanguageServer{Language: "bad", Extensions: []string{".bad"}, Command: "-rf"}
	sameID := CustomLanguageServer{Language: "elixir", Extensions: []string{".other"}, Command: "x"}
	sameExt := CustomLanguageServer{Language: "second", Extensions: []string{".EXS"}, Command: "x"}
	good := CustomLanguageServer{Language: "good", Extensions: []string{".good"}, Command: "g"}
	got := normalizeCustomLanguageServers([]CustomLanguageServer{broken, elixir(), sameID, sameExt, good})
	if len(got) != 2 || got[0].Language != "elixir" || got[1].Language != "good" {
		t.Fatalf("got %+v, want elixir and good in order", got)
	}
	s := Normalize(Settings{CustomLanguageServers: []CustomLanguageServer{broken, good}})
	if err := Validate(s); err != nil || len(s.CustomLanguageServers) != 1 {
		t.Errorf("Normalize left %+v (%v)", s.CustomLanguageServers, err)
	}
	if got := normalizeCustomLanguageServers(nil); got == nil || len(got) != 0 {
		t.Errorf("nil list became %v; want an empty list", got)
	}
}

func TestCustomLanguagesFillDefaults(t *testing.T) {
	s := Default()
	s.CustomLanguageServers = []CustomLanguageServer{
		{Language: "elixir", Extensions: []string{".EX"}, Command: "els", Args: []string{"--stdio"}},
		{Language: "x", Label: "Ex", LanguageID: "x2", Filenames: []string{"X"}, Command: "/bin/x"},
	}
	got := s.CustomLanguages()
	if got[0].Label != "Elixir" || got[0].LanguageID != "elixir" || got[0].Extensions[0] != ".ex" || !slices.Equal(got[0].Command, []string{"els", "--stdio"}) {
		t.Errorf("got %+v", got[0])
	}
	if got[1].Label != "Ex" || got[1].LanguageID != "x2" || got[1].Filenames[0] != "X" {
		t.Errorf("got %+v", got[1])
	}
}

func TestCloneDoesNotShareCustomLanguageServers(t *testing.T) {
	s := Default()
	s.CustomLanguageServers = []CustomLanguageServer{elixir()}
	c := s.Clone()
	c.CustomLanguageServers[0].Extensions[0] = ".changed"
	c.CustomLanguageServers[0].Language = "changed"
	if s.CustomLanguageServers[0].Extensions[0] != ".ex" || s.CustomLanguageServers[0].Language != "elixir" {
		t.Error("Clone shares the list")
	}
}

func TestCheckCustomLanguageServersGivesNotesAndErrors(t *testing.T) {
	list := []CustomLanguageServer{
		elixir(),
		{Language: "go", Extensions: []string{".go2"}, Command: "x"},
		{Language: "bad", Extensions: []string{".b"}, Command: "bin/x"},
		{Language: "elixir", Extensions: []string{".zzz"}, Command: "x"},
	}
	if got := CheckCustomLanguageServers([]CustomLanguageServer{{Extensions: []string{".x"}, Command: "x"}}); len(got) != 1 || got[0].Error == "" {
		t.Errorf("an entry without a language = %+v, want an error", got)
	}
	got := CheckCustomLanguageServers(list)
	if len(got) != 4 || got[0] != (CustomLanguageCheck{}) {
		t.Fatalf("got %+v", got)
	}
	if got[1].Error != "" || !strings.Contains(got[1].Note, "Flint's own Go server") {
		t.Errorf("entry 1 = %+v", got[1])
	}
	if !strings.Contains(got[2].Error, "must be absolute") || got[2].Note != "" {
		t.Errorf("entry 2 = %+v", got[2])
	}
	if !strings.Contains(got[3].Error, "used twice") {
		t.Errorf("entry 3 = %+v", got[3])
	}
	// A collision with a built-in language is a note, never an error: a later
	// Flint may add a built-in for what the user configured.
	s := Default()
	s.CustomLanguageServers = list[1:2]
	if err := Validate(s); err != nil {
		t.Errorf("Validate() = %v", err)
	}
}

func TestParseCustomLanguageWithoutLanguage(t *testing.T) {
	_, err := Parse([]byte(`{"customLanguageServers":[{"command":"x","extensions":[".x"]}]}`))
	var p *Problem
	if !errors.As(err, &p) || p.Key != "customLanguageServers" {
		t.Fatalf("Parse() error = %v, want a Problem for customLanguageServers", err)
	}
}

func TestCheckRepeatedFileTypes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		list    []CustomLanguageServer
		wantErr bool
	}{
		{"same type twice in one entry", []CustomLanguageServer{{Language: "a", Extensions: []string{".ex", ".ex"}, Command: "x"}}, false},
		{"same type in two entries", []CustomLanguageServer{
			{Language: "a", Extensions: []string{".ex"}, Command: "x"},
			{Language: "b", Extensions: []string{".EX"}, Command: "x"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckCustomLanguageServers(tc.list)
			if e := got[len(got)-1].Error; (e != "") != tc.wantErr {
				t.Errorf("error = %q, want error: %v", e, tc.wantErr)
			}
		})
	}
}
