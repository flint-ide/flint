package syntax

import (
	"strings"
	"testing"

	"flint/nativeui/editor/buffer"
)

// The mapping mirrors languageFor in frontend/src/lib/language.ts.
func TestLanguageOf(t *testing.T) {
	cases := []struct{ path, want string }{
		{"main.go", LangGo}, {"/a/b/x.py", LangPython},
		{"a.js", LangJavaScript}, {"a.jsx", LangJavaScript}, {"a.mjs", LangModule}, {"a.ts", LangTypeScript}, {"a.tsx", LangTSX},
		{"a.json", LangJSON}, {"a.yaml", LangYAML}, {"a.yml", LangYAML}, {"README.md", LangMarkdown},
		{"index.html", LangHTML}, {"s.css", LangCSS}, {"q.sql", LangSQL},
		{"x.sh", LangShell}, {"x.mk", LangShell}, {"x.bash", LangShell}, {"x.zsh", LangShell},
		{"go.mod", LangGoMod}, {"go.work", LangGoMod}, {"go.sum", LangGoMod}, {"a.mod", LangGoMod},
		{"c.toml", LangTOML}, {"m.proto", LangProto}, {"a.env", LangProperties}, {"a.ini", LangProperties},
		{"a.xml", LangXML}, {"a.rs", LangRust}, {"a.http", LangHTTP}, {"a.rest", LangHTTP},
		{"Dockerfile", LangDockerfile}, {"Dockerfile.dev", LangDockerfile}, {"sub/Dockerfile", LangDockerfile},
		{".env", LangProperties}, {".env.local", LangProperties}, {".envrc", LangProperties},
		{"Makefile", LangShell}, {"makefile", LangShell}, {"GNUmakefile", LangShell},
		{".gitignore", LangShell}, {".dockerignore", LangShell}, {".npmrc", LangProperties}, {".editorconfig", LangProperties},
		// extensions are case-insensitive, names are not
		{"A.GO", LangGo}, {"X.Yaml", LangYAML}, {"dockerfile", ""}, {"MAKEFILE", ""},
		// a leading dot alone is no extension
		{".go", ""}, {".json", ""}, {"dir.go/file", ""},
		// not highlighted by the web editor
		{"a.txt", ""}, {"a.htm", ""}, {"a.cjs", ""}, {"a.markdown", ""}, {"a", ""}, {"", ""}, {"a.", ""},
	}
	for _, c := range cases {
		if got := LanguageOf(c.path); got != c.want {
			t.Errorf("LanguageOf(%q) = %q, want %q", c.path, got, c.want)
		}
	}
}

func TestEveryLanguageHasATokenizer(t *testing.T) {
	seen := map[string]bool{}
	for _, l := range byExtension {
		seen[l] = true
	}
	for _, l := range byName {
		seen[l] = true
	}
	for l := range seen {
		if TokenizerFor(l) == nil {
			t.Errorf("language %q has no tokenizer", l)
		}
	}
	for _, l := range allLangs {
		if TokenizerFor(l) == nil || samples[l] == "" {
			t.Errorf("language %q: tokenizer or sample missing", l)
		}
	}
	if TokenizerFor("cobol") != nil || TokenizerFor("") != nil {
		t.Error("unknown language got a tokenizer")
	}
}

func TestForFile(t *testing.T) {
	if _, ok := ForFile("notes.txt").(None); !ok {
		t.Error("an unknown file type should get None")
	}
	h := ForFile("a/b.ts")
	b := buffer.New("const x: Foo = `a\nb`")
	h.Reset(b)
	h.Update(b.LineCount())
	sp := h.Spans(1)
	if len(sp) != 1 || sp[0].Kind != String {
		t.Fatalf("template literal continuation: %v", sp)
	}
	if ForFile("x.go") == ForFile("x.go") {
		t.Error("ForFile must return a new highlighter each time")
	}
}

// Every language's incremental highlighting after edits matches
// highlighting the edited text from scratch (the states carry whatever
// multi-line constructs need).
func TestIncrementalMatchesFullAllLanguages(t *testing.T) {
	for _, lang := range allLangs {
		t.Run(lang, func(t *testing.T) {
			src := strings.Repeat(samples[lang], 6)
			b := buffer.New(src)
			h := NewIncremental(TokenizerFor(lang))
			h.Reset(b)
			h.Update(b.LineCount())
			// edits that open and close constructs
			for _, ins := range []string{"/*", "`", "\"\"\"", "<!--", "'''", "$$", "\"", "<script>", "```", "<<EOF", "|", "r#\""} {
				for _, line := range []int{1, 3, 7} {
					if line >= b.LineCount() {
						continue
					}
					res, err := b.Apply([]buffer.Edit{{From: buffer.Pos{Line: line}, To: buffer.Pos{Line: line}, Text: ins}})
					if err != nil {
						t.Fatal(err)
					}
					for _, c := range res.Changes {
						h.Changed(c)
					}
					h.Update(b.LineCount())
					fresh := NewIncremental(TokenizerFor(lang))
					fresh.Reset(b)
					fresh.Update(b.LineCount())
					for i := 0; i < b.LineCount(); i++ {
						if !equalSpans(h.Spans(i), fresh.Spans(i)) {
							t.Fatalf("after inserting %q at line %d: line %d %q differs:\n inc  %v\n full %v", ins, line, i, b.Line(i), h.Spans(i), fresh.Spans(i))
						}
					}
				}
			}
		})
	}
}

func equalSpans(a, b []Span) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
