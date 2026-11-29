package lsp

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestSpecsAreComplete(t *testing.T) {
	seenLang := map[string]bool{}
	seenExt := map[string]string{}
	for _, s := range specs {
		if seenLang[s.Language] {
			t.Errorf("language %q listed twice", s.Language)
		}
		seenLang[s.Language] = true
		if s.Label == "" || len(s.Candidates) == 0 || s.Install == "" || len(s.Extensions) == 0 {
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
	}
	// Languages beyond these four come from extensions, not the core.
	if len(specs) != 4 {
		t.Errorf("%d built-in languages, want 4", len(specs))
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
	if want := []string{"go", "typescript"}; !slices.Equal(free, want) {
		t.Errorf("languages without a Trust reason = %v, want %v", free, want)
	}
}

func TestLanguageForBuiltinFileTypes(t *testing.T) {
	tests := []struct{ path, language, id string }{
		{"/p/a.go", "go", "go"},
		{"/p/a.ts", "typescript", "typescript"},
		{"/p/a.tsx", "typescript", "typescriptreact"},
		{"/p/a.js", "typescript", "javascript"},
		{"/p/a.jsx", "typescript", "javascriptreact"},
		{"/p/a.PY", "python", "python"},
		{"/p/a.pyi", "python", "python"},
		{"/p/a.rs", "rust", "rust"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			language, id, ok := languageFor(tt.path)
			if !ok || language != tt.language || id != tt.id {
				t.Errorf("languageFor() = %q, %q, %v; want %q, %q", language, id, ok, tt.language, tt.id)
			}
		})
	}
	// These come from extensions (github.com/flint-ide/extensions), not the core.
	for _, p := range []string{"/p/a.txt", "/p/a.md", "/p/Makefile", "/p/a.c", "/p/a.cpp", "/p/A.java", "/p/a.rb", "/p/Gemfile", "/p/a.php", "/p/run.sh", "/p/a.yml", "/p/Cargo.toml"} {
		if _, _, ok := languageFor(p); ok {
			t.Errorf("languageFor(%s) has a built-in server", p)
		}
	}
}

// The first candidate wins when several are installed.
func TestResolveCommandPrefersFirstCandidate(t *testing.T) {
	spec, _ := builtinSpec("typescript")
	got, _ := spec.resolveCommand(func(name string) (string, error) { return "/bin/" + name, nil })
	if !slices.Equal(got, []string{"/bin/vtsls", "--stdio"}) {
		t.Errorf("got %v", got)
	}
	got, ok := spec.resolveCommand(func(string) (string, error) { return "", os.ErrNotExist })
	if ok || got != nil {
		t.Errorf("nothing installed: got %v, %v", got, ok)
	}
}
