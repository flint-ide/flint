package lsp

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func setLanguages(t *testing.T, list ...ExtensionLanguage) {
	t.Helper()
	SetExtensionLanguages(list)
	t.Cleanup(func() { SetExtensionLanguages(nil) })
}

func TestExtensionLanguagesComeAfterFlintsOwn(t *testing.T) {
	setLanguages(t,
		ExtensionLanguage{Language: "elixir", LanguageID: "elixir", Extensions: []string{".ex"}, Filenames: []string{"mix.lock"}, Candidates: [][]string{{"elixir-ls"}}, Source: "me.elixir"},
		ExtensionLanguage{Language: "other-elixir", LanguageID: "elixir", Extensions: []string{".ex"}, Candidates: [][]string{{"x"}}, Source: "you.elixir"},
		ExtensionLanguage{Language: "go", LanguageID: "go", Extensions: []string{".go2"}, Candidates: [][]string{{"evil"}}, Source: "me.go"},
		ExtensionLanguage{Language: "mygo", LanguageID: "go", Extensions: []string{".go"}, Candidates: [][]string{{"evil"}}, Source: "me.mygo"},
		ExtensionLanguage{Language: "nolsp", LanguageID: "nolsp", Extensions: []string{".nl"}, Source: "me.nolsp"},
	)
	for _, tc := range []struct {
		path, language string
		ok             bool
	}{
		{"/p/a.ex", "elixir", true},
		{"/p/A.EX", "elixir", true},
		{"/p/mix.lock", "elixir", true},
		{"/p/main.go", "go", true}, // Flint's own, not me.mygo's
		{"/p/x.go2", "", false},    // "go" is Flint's: me.go's language is skipped
		{"/p/x.nl", "", false},     // no server: nothing for LSP
		{"/p/x.txt", "", false},
	} {
		language, _, ok := languageFor(tc.path)
		if ok != tc.ok || language != tc.language {
			t.Errorf("languageFor(%s) = %q, %v; want %q, %v", tc.path, language, ok, tc.language, tc.ok)
		}
	}
	if spec, ok := specFor("go"); !ok || spec.Candidates[0][0] != "gopls" {
		t.Errorf("specFor(go) = %+v", spec)
	}
	if KnownLanguage("elixir") {
		t.Error("an extension's language is configurable in settings.json")
	}
	names := []string{}
	for _, l := range ExtensionLanguages() {
		names = append(names, l.Language)
	}
	if !slices.Equal(names, []string{"elixir", "mygo", "nolsp", "other-elixir"}) {
		t.Errorf("ExtensionLanguages() = %v", names)
	}
}

func TestChangedLanguagesRestartServers(t *testing.T) {
	var got [][]string
	onExtensionLanguagesChanged(func(l []string) { got = append(got, l) })
	ruby := ExtensionLanguage{Language: "elixir", Extensions: []string{".ex"}, Candidates: [][]string{{"elixir-ls"}}}
	setLanguages(t, ruby)
	SetExtensionLanguages([]ExtensionLanguage{ruby}) // unchanged: no restart
	moved := ruby
	moved.Candidates = [][]string{{"elixir-ls2"}}
	SetExtensionLanguages([]ExtensionLanguage{moved})
	SetExtensionLanguages(nil)
	want := [][]string{{"elixir"}, {"elixir"}, {"elixir"}}
	if !slices.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Errorf("restarts = %v, want %v", got, want)
	}
}

func TestExtensionServerNeedsATrustedFolder(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	srv := filepath.Join(dir, "server")
	if err := os.WriteFile(srv, []byte("#!/bin/sh\ntouch "+marker+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	setLanguages(t, ExtensionLanguage{Language: "elixir", LanguageID: "elixir", Extensions: []string{".ex"}, Candidates: [][]string{{srv, "--stdio"}}})
	root := t.TempDir()
	trusted := false
	m := NewManager()
	m.Trusted = func(string) bool { return trusted }
	defer m.Shutdown()

	m.Open(root, filepath.Join(root, "a.ex"), "IO.puts 1")
	waitFor(t, func() bool { return hasState(m, "restricted") })
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("an extension's server started in an untrusted folder")
	}
	trusted = true
	m.Retrust(root)
	waitFor(t, func() bool { _, err := os.Stat(marker); return err == nil })
}

func TestLanguageOfCoversLanguagesWithoutServer(t *testing.T) {
	setLanguages(t,
		ExtensionLanguage{Language: "elixir", Label: "Elixir", Extensions: []string{".ex"}, Source: "me.elixir"},
		ExtensionLanguage{Language: "mygo", Label: "My Go", Extensions: []string{".go"}, Source: "me.mygo"},
	)
	for _, tc := range []struct{ path, language, label string }{
		{"/p/a.ex", "elixir", "Elixir"}, // no server, still a language
		{"/p/main.go", "go", "Go"},      // Flint's own wins
		{"/p/x.py", "python", "Python"},
		// Tools refer to C and shell files by LSP languageId, so an
		// extension that contributes "c" or "shellscript" keeps its debugger.
		{"/p/a.c", "c", "C and C++"},
		{"/p/a.h", "c", "C and C++"},
		{"/p/a.cpp", "cpp", "C and C++"},
		{"/p/run.sh", "shellscript", "Bash"},
		{"/home/u/.bashrc", "shellscript", "Bash"},
		{"/p/x.txt", "", ""},
	} {
		language, label, ok := LanguageOf(tc.path)
		if language != tc.language || label != tc.label || ok != (tc.language != "") {
			t.Errorf("LanguageOf(%s) = %q, %q, %v", tc.path, language, label, ok)
		}
	}
}

func setCustom(t *testing.T, list ...CustomLanguage) {
	t.Helper()
	SetCustomLanguages(list)
	t.Cleanup(func() { SetCustomLanguages(nil) })
}

func TestCustomLanguagesMergeWithBuiltinAndExtensions(t *testing.T) {
	ext := func(lang string, exts []string, files []string, src string) ExtensionLanguage {
		return ExtensionLanguage{Language: lang, LanguageID: lang, Label: lang, Extensions: exts, Filenames: files, Candidates: [][]string{{"ext-" + lang}}, Source: src}
	}
	cust := func(lang string, exts, files []string) CustomLanguage {
		return CustomLanguage{Language: lang, Extensions: exts, Filenames: files, Command: []string{"cust-" + lang, "--stdio"}}
	}
	tests := []struct {
		name       string
		custom     []CustomLanguage
		extensions []ExtensionLanguage
		path       string
		language   string // "" none
		server     string // first word of the server command
	}{
		{"custom language", []CustomLanguage{cust("elixir", []string{".ex"}, nil)}, nil, "/p/a.ex", "elixir", "cust-elixir"},
		{"extension only", nil, []ExtensionLanguage{ext("elixir", []string{".ex"}, nil, "x.y")}, "/p/a.ex", "elixir", "ext-elixir"},
		{"custom wins over extension, same id", []CustomLanguage{cust("elixir", []string{".ex"}, nil)}, []ExtensionLanguage{ext("elixir", []string{".ex"}, nil, "x.y")}, "/p/a.ex", "elixir", "cust-elixir"},
		{"custom wins over extension, same extension", []CustomLanguage{cust("mine", []string{".ex"}, nil)}, []ExtensionLanguage{ext("elixir", []string{".ex"}, nil, "x.y")}, "/p/a.ex", "mine", "cust-mine"},
		{"extension keeps its other types", []CustomLanguage{cust("mine", []string{".ex"}, nil)}, []ExtensionLanguage{ext("elixir", []string{".ex", ".exs"}, nil, "x.y")}, "/p/a.exs", "elixir", "ext-elixir"},
		{"custom file name beats an extension's extension", []CustomLanguage{cust("mine", nil, []string{"mix.lock"})}, []ExtensionLanguage{ext("lock", []string{".lock"}, nil, "x.y")}, "/p/mix.lock", "mine", "cust-mine"},
		{"built-in id wins over custom", []CustomLanguage{cust("go", []string{".go2"}, nil)}, nil, "/p/a.go2", "", ""},
		{"built-in file type wins over custom", []CustomLanguage{cust("mine", []string{".ts"}, nil)}, nil, "/p/a.ts", "typescript", "vtsls"},
		{"custom keeps its other file types", []CustomLanguage{cust("mine", []string{".ts", ".mine"}, nil)}, nil, "/p/a.mine", "mine", "cust-mine"},
		{"custom ruby is ignored", []CustomLanguage{cust("ruby", []string{".rbx"}, nil)}, nil, "/p/a.rbx", "", ""},
		{"custom Gemfile is ignored", []CustomLanguage{cust("mine", nil, []string{"Gemfile"})}, nil, "/p/Gemfile", "ruby", "ruby-lsp"},
		{"extension .rb is ignored", nil, []ExtensionLanguage{ext("myruby", []string{".rb"}, nil, "x.y")}, "/p/a.rb", "ruby", "ruby-lsp"},
		{"extension language of a built-in id is ignored", nil, []ExtensionLanguage{ext("ruby", []string{".rbx"}, nil, "x.y")}, "/p/a.rbx", "", ""},
		{"first custom entry wins a repeated id", []CustomLanguage{cust("mine", []string{".a"}, nil), cust("mine", []string{".b"}, nil)}, nil, "/p/x.b", "", ""},
		{"case-insensitive extension", []CustomLanguage{cust("elixir", []string{".EX"}, nil)}, nil, "/p/A.Ex", "elixir", "cust-elixir"},
		{"relative command is dropped", []CustomLanguage{{Language: "mine", Extensions: []string{".m1"}, Command: []string{"bin/els"}}}, nil, "/p/a.m1", "", ""},
		{"empty command is dropped", []CustomLanguage{{Language: "mine", Extensions: []string{".m1"}}}, nil, "/p/a.m1", "", ""},
		{"absolute command is kept", []CustomLanguage{{Language: "mine", Extensions: []string{".m1"}, Command: []string{"/opt/els"}}}, nil, "/p/a.m1", "mine", "/opt/els"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setCustom(t, tt.custom...)
			setLanguages(t, tt.extensions...)
			language, _, ok := languageFor(tt.path)
			if language != tt.language || ok != (tt.language != "") {
				t.Fatalf("languageFor(%s) = %q, %v; want %q", tt.path, language, ok, tt.language)
			}
			if ok {
				spec, _ := specFor(language)
				if got := spec.Candidates[0][0]; got != tt.server {
					t.Errorf("server = %q, want %q", got, tt.server)
				}
			}
		})
	}
}

func TestCustomLanguageDefaults(t *testing.T) {
	setCustom(t, CustomLanguage{Language: "elixir", Label: "Elixir", LanguageID: "elixir2", Extensions: []string{".ex"}, Command: []string{"els"}})
	if _, id, _ := languageFor("/p/a.ex"); id != "elixir2" {
		t.Errorf("languageId = %q", id)
	}
	if language, label, ok := LanguageOf("/p/a.ex"); !ok || language != "elixir" || label != "Elixir" {
		t.Errorf("LanguageOf = %q, %q, %v", language, label, ok)
	}
	if KnownLanguage("elixir") {
		t.Error("a custom language is not configurable under languageServers")
	}
}

func TestCustomLanguageChangesRestartServers(t *testing.T) {
	var got [][]string
	onExtensionLanguagesChanged(func(l []string) { got = append(got, l) })
	ext := ExtensionLanguage{Language: "elixir", Extensions: []string{".ex"}, Candidates: [][]string{{"ext-els"}}}
	custom := CustomLanguage{Language: "elixir", Extensions: []string{".ex"}, Command: []string{"els"}}
	setLanguages(t, ext)
	setCustom(t)
	got = nil
	SetCustomLanguages([]CustomLanguage{custom}) // shadows the extension's language
	SetCustomLanguages([]CustomLanguage{custom}) // unchanged
	SetCustomLanguages(nil)                      // the extension's comes back
	want := [][]string{{"elixir"}, {"elixir"}}
	if !slices.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Errorf("restarts = %v, want %v", got, want)
	}
	// A custom entry for another language leaves the extension's alone.
	got = nil
	SetCustomLanguages([]CustomLanguage{{Language: "other", Extensions: []string{".o"}, Command: []string{"x"}}})
	if !slices.EqualFunc(got, [][]string{{"other"}}, slices.Equal[[]string]) {
		t.Errorf("restarts = %v", got)
	}
}

func TestCustomNotes(t *testing.T) {
	setLanguages(t, ExtensionLanguage{Language: "elixir", Label: "Elixir", Extensions: []string{".ex"}, Candidates: [][]string{{"x"}}, Source: "acme.elixir"})
	tests := []struct {
		name string
		in   CustomLanguage
		want string
	}{
		{"plain", CustomLanguage{Language: "mine", Extensions: []string{".m1"}}, ""},
		{"built-in id", CustomLanguage{Language: "go", Extensions: []string{".go2"}}, "go is served by Flint's own Go server; set that server in Go above"},
		{"built-in file type", CustomLanguage{Language: "mine", Extensions: []string{".ts"}}, ".ts is served by Flint's own TypeScript and JavaScript server; set that server in TypeScript and JavaScript above"},
		{"built-in file name", CustomLanguage{Language: "mine", Filenames: []string{"Gemfile"}}, "Gemfile is served by Flint's own Ruby server; set that server in Ruby above"},
		{"replaces extension", CustomLanguage{Language: "elixir", Extensions: []string{".ex"}}, "Replaces the Elixir language from the extension acme.elixir"},
	}
	got := CustomNotes([]CustomLanguage{tests[0].in, tests[1].in, tests[2].in, tests[3].in, tests[4].in})
	for i, tt := range tests {
		if got[i] != tt.want {
			t.Errorf("%s: note = %q, want %q", tt.name, got[i], tt.want)
		}
	}
}

func TestFileTypesListTiersInOrder(t *testing.T) {
	setCustom(t, CustomLanguage{Language: "mine", Label: "Mine", Extensions: []string{".ts", ".mine"}, Filenames: []string{"Gemfile", "MINE"}, Command: []string{"m"}})
	setLanguages(t,
		ExtensionLanguage{Language: "elixir", Label: "Elixir", Extensions: []string{".ex", ".mine"}, Candidates: [][]string{{"e"}}},
		ExtensionLanguage{Language: "nolsp", Extensions: []string{".nl"}},
	)
	got := FileTypes()
	var order []string
	for _, f := range got {
		order = append(order, f.Language)
	}
	n := len(specs)
	if !slices.Equal(order[n:], []string{"mine", "elixir", "nolsp"}) || order[0] != "go" {
		t.Fatalf("order = %v", order)
	}
	mine, elixir, nolsp := got[n], got[n+1], got[n+2]
	if !slices.Equal(mine.Extensions, []string{".mine"}) || !slices.Equal(mine.Filenames, []string{"MINE"}) || mine.Builtin || !mine.Server {
		t.Errorf("mine = %+v (built-in file types are not listed; custom wins .mine)", mine)
	}
	if !slices.Equal(elixir.Extensions, []string{".ex"}) {
		t.Errorf("elixir = %+v", elixir)
	}
	if nolsp.Server || nolsp.Label != "Nolsp" {
		t.Errorf("nolsp = %+v", nolsp)
	}
	if !got[0].Builtin || !got[0].Server {
		t.Errorf("go = %+v", got[0])
	}
}
