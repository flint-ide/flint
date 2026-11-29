package lsp

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestSpecsAreComplete(t *testing.T) {
	seenLang := map[string]bool{}
	seenExt := map[string]string{}
	seenName := map[string]string{}
	for _, s := range specs {
		if seenLang[s.Language] {
			t.Errorf("language %q listed twice", s.Language)
		}
		seenLang[s.Language] = true
		if s.Label == "" || len(s.Candidates) == 0 || s.Install == "" || len(s.Extensions)+len(s.Filenames) == 0 {
			t.Errorf("%s: spec is incomplete: %+v", s.Language, s)
		}
		for e := range s.Extensions {
			if e != "" && e[0] != '.' || e != strings.ToLower(e) {
				t.Errorf("%s: extension %q must be lower-case with a dot", s.Language, e)
			}
			if other, dup := seenExt[e]; dup {
				t.Errorf("%s claims %s, which %s has", s.Language, e, other)
			}
			seenExt[e] = s.Language
		}
		for f := range s.Filenames {
			if other, dup := seenName[f]; dup {
				t.Errorf("%s claims %s, which %s has", s.Language, f, other)
			}
			seenName[f] = s.Language
		}
	}
	if len(specs) != 16 {
		t.Errorf("%d built-in languages, want 16", len(specs))
	}
}

// Which languages run without a trusted folder is a security decision: a
// language joins this set only by changing this test.
func TestOnlyReviewedLanguagesRunWithoutTrust(t *testing.T) {
	var free []string
	for _, s := range specs {
		if s.Trust == "" {
			free = append(free, s.Language)
		}
	}
	slices.Sort(free)
	if want := []string{"bash", "cpp", "go", "typescript"}; !slices.Equal(free, want) {
		t.Errorf("languages without a Trust reason = %v, want %v", free, want)
	}
}

func TestLanguageForBuiltinFileTypes(t *testing.T) {
	tests := []struct{ path, language, id string }{
		{"/p/a.go", "go", "go"},
		{"/p/a.tsx", "typescript", "typescriptreact"},
		{"/p/a.js", "typescript", "javascript"},
		{"/p/a.h", "cpp", "c"},
		{"/p/a.c", "cpp", "c"},
		{"/p/a.hpp", "cpp", "cpp"},
		{"/p/A.CPP", "cpp", "cpp"},
		{"/p/A.java", "java", "java"},
		{"/p/a.cs", "csharp", "csharp"},
		{"/p/a.kts", "kotlin", "kotlin"},
		{"/p/a.swift", "swift", "swift"},
		{"/p/Gemfile", "ruby", "ruby"},
		{"/p/Rakefile", "ruby", "ruby"},
		{"/p/a.gemspec", "ruby", "ruby"},
		{"/p/a.php", "php", "php"},
		{"/p/build.zig.zon", "zig", "zig"},
		{"/p/a.lua", "lua", "lua"},
		{"/p/run.sh", "bash", "shellscript"},
		{"/home/u/.bashrc", "bash", "shellscript"},
		{"/p/a.yml", "yaml", "yaml"},
		{"/p/Cargo.toml", "toml", "toml"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			language, id, ok := languageFor(tt.path)
			if !ok || language != tt.language || id != tt.id {
				t.Errorf("languageFor() = %q, %q, %v; want %q, %q", language, id, ok, tt.language, tt.id)
			}
		})
	}
	for _, p := range []string{"/p/a.txt", "/p/a.md", "/p/Makefile", "/p/a.ex"} {
		if _, _, ok := languageFor(p); ok {
			t.Errorf("languageFor(%s) has a server", p)
		}
	}
}

func TestResolveCommandOfNewSpecs(t *testing.T) {
	tests := []struct {
		language string
		only     string // the one binary installed ("" none)
		want     []string
	}{
		{"cpp", "clangd", []string{"/bin/clangd"}},
		{"java", "jdtls", []string{"/bin/jdtls"}},
		{"csharp", "csharp-ls", []string{"/bin/csharp-ls"}},
		{"csharp", "OmniSharp", []string{"/bin/OmniSharp", "-lsp"}},
		{"kotlin", "kotlin-lsp", []string{"/bin/kotlin-lsp", "--stdio"}},
		{"kotlin", "kotlin-language-server", []string{"/bin/kotlin-language-server"}},
		{"swift", "sourcekit-lsp", []string{"/bin/sourcekit-lsp"}},
		{"ruby", "ruby-lsp", []string{"/bin/ruby-lsp"}},
		{"ruby", "solargraph", []string{"/bin/solargraph", "stdio"}},
		{"php", "intelephense", []string{"/bin/intelephense", "--stdio"}},
		{"php", "phpactor", []string{"/bin/phpactor", "language-server"}},
		{"zig", "zls", []string{"/bin/zls"}},
		{"lua", "lua-language-server", []string{"/bin/lua-language-server"}},
		{"bash", "bash-language-server", []string{"/bin/bash-language-server", "start"}},
		{"yaml", "yaml-language-server", []string{"/bin/yaml-language-server", "--stdio"}},
		{"toml", "taplo", []string{"/bin/taplo", "lsp", "stdio"}},
		{"ruby", "", nil},
		{"cpp", "gopls", nil},
	}
	for _, tt := range tests {
		t.Run(tt.language+"/"+tt.only, func(t *testing.T) {
			spec, ok := builtinSpec(tt.language)
			if !ok {
				t.Fatalf("no spec for %s", tt.language)
			}
			got, found := spec.resolveCommand(func(name string) (string, error) {
				if name == tt.only {
					return "/bin/" + name, nil
				}
				return "", os.ErrNotExist
			})
			if found != (tt.want != nil) || !slices.Equal(got, tt.want) {
				t.Errorf("resolveCommand() = %v, %v; want %v", got, found, tt.want)
			}
		})
	}
}

// The first candidate wins when both are installed.
func TestResolveCommandPrefersFirstCandidate(t *testing.T) {
	spec, _ := builtinSpec("ruby")
	got, _ := spec.resolveCommand(func(name string) (string, error) { return "/bin/" + name, nil })
	if !slices.Equal(got, []string{"/bin/ruby-lsp"}) {
		t.Errorf("got %v", got)
	}
}

func TestMissingNewServerShowsInstallHint(t *testing.T) {
	m := NewManager()
	m.lookPath = func(string) (string, error) { return "", os.ErrNotExist }
	_, err := m.commandFor(key{root: t.TempDir(), language: "ruby"})
	if !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("err = %v, want ErrNotInstalled", err)
	}
	for _, want := range []string{"Ruby", "gem install ruby-lsp"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message %q lacks %q", err, want)
		}
	}
}
