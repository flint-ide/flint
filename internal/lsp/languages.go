package lsp

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// serverSpec is the one unit that describes a built-in language: its file
// types, its servers and why they may need a trusted folder. The lookup
// tables below are derived from specs.
type serverSpec struct {
	// Language groups file types served by one server process ("python").
	Language string
	// Label is the language's name for people ("Python").
	Label string
	// Extensions map a lower-case extension with the dot to the LSP languageId.
	Extensions map[string]string
	// Candidates are tried in order; the first one on PATH wins.
	Candidates [][]string
	// Install is a hint shown when no candidate is installed.
	Install string
	// Trust is why the server needs a trusted folder (it runs the folder's
	// code, a tool the folder names, or fetches what the folder names);
	// "" runs it anywhere.
	Trust string
	// Settings answer the server's workspace/configuration requests, by
	// section: what the server must be told before it offers a feature Flint
	// shows (inlay hints are off by default in gopls and vtsls).
	Settings map[string]any
}

// ext builds an Extensions map from one languageId and its extensions.
func ext(id string, exts ...string) map[string]string {
	m := make(map[string]string, len(exts))
	for _, e := range exts {
		m[e] = id
	}
	return m
}

func merge(maps ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

var specs = []serverSpec{
	{
		Language: "go", Label: "Go", Extensions: ext("go", ".go"), Candidates: [][]string{{"gopls"}}, Install: "go install golang.org/x/tools/gopls@latest",
		Settings: goSettings,
	},
	{
		Language: "typescript", Label: "TypeScript and JavaScript",
		Extensions: merge(
			ext("typescript", ".ts", ".mts", ".cts"), ext("typescriptreact", ".tsx"),
			ext("javascript", ".js", ".mjs", ".cjs"), ext("javascriptreact", ".jsx")),
		Candidates: [][]string{{"vtsls", "--stdio"}, {"typescript-language-server", "--stdio"}},
		Install:    "npm i -g @vtsls/language-server   (or typescript-language-server typescript)",
		Settings:   map[string]any{"typescript": tsSettings, "javascript": tsSettings},
	},
	{
		Language: "python", Label: "Python", Extensions: ext("python", ".py", ".pyi"),
		Candidates: [][]string{{"basedpyright-langserver", "--stdio"}, {"pyright-langserver", "--stdio"}, {"pylsp"}},
		Install:    "pipx install basedpyright   (or npm i -g pyright)",
		Trust:      "the Python language server runs the folder's interpreter",
	},
	{
		Language: "rust", Label: "Rust", Extensions: ext("rust", ".rs"), Candidates: [][]string{{"rust-analyzer"}},
		Install: "rustup component add rust-analyzer",
		Trust:   "rust-analyzer runs the folder's build scripts and proc macros",
	},
}

// goSettings turn on what gopls has but leaves off.
var goSettings = map[string]any{"gopls": map[string]any{
	"semanticTokens": true, // on by default only in newer versions
	"hints": map[string]any{
		"assignVariableTypes":    true,
		"compositeLiteralFields": true,
		"constantValues":         true,
		"functionTypeParameters": true,
		"parameterNames":         true,
		"rangeVariableTypes":     true,
	},
}}

// tsSettings are vtsls's hints, in VS Code's setting names; the other server
// takes the same choices as tslsPreferences.
var tsSettings = map[string]any{"inlayHints": map[string]any{
	"parameterNames":          map[string]any{"enabled": "literals"},
	"parameterTypes":          map[string]any{"enabled": true},
	"variableTypes":           map[string]any{"enabled": true},
	"functionLikeReturnTypes": map[string]any{"enabled": true},
	"enumMemberValues":        map[string]any{"enabled": true},
}}

// tslsPreferences are typescript-language-server's, sent in initialize.
var tslsPreferences = map[string]any{
	"includeInlayParameterNameHints":          "literals",
	"includeInlayFunctionParameterTypeHints":  true,
	"includeInlayVariableTypeHints":           true,
	"includeInlayFunctionLikeReturnTypeHints": true,
	"includeInlayEnumMemberValueHints":        true,
}

// builtinByExt indexes specs by file extension. A test checks that no
// extension is claimed twice.
var builtinByExt = indexSpecs()

type fileKind struct{ language, languageID string }

func indexSpecs() map[string]fileKind {
	byExt := map[string]fileKind{}
	for _, s := range specs {
		for e, id := range s.Extensions {
			byExt[e] = fileKind{s.Language, id}
		}
	}
	return byExt
}

// builtinFor finds Flint's own language for path by its extension.
func builtinFor(path string) (fileKind, bool) {
	k, ok := builtinByExt[strings.ToLower(filepath.Ext(path))]
	return k, ok
}

// displayName is a language's name for people ("Python", not "python"):
// Flint's own name, an extension's label, else the id capitalized.
func displayName(language string) string {
	if s, ok := builtinSpec(language); ok {
		return s.Label
	}
	if l, ok := extensionLanguage(language); ok && l.Label != "" {
		return l.Label
	}
	if language == "" {
		return "this language"
	}
	return strings.ToUpper(language[:1]) + language[1:]
}

// languageFor returns the server language and LSP languageId for a path:
// Flint's own languages first, then an extension's that has a server.
func languageFor(path string) (language, languageID string, ok bool) {
	if k, ok := builtinFor(path); ok {
		return k.language, k.languageID, true
	}
	if l, ok := extensionLanguageFor(path); ok && len(l.Candidates) > 0 {
		return l.Language, l.LanguageID, true
	}
	return "", "", false
}

// specFor is a language's server: Flint's own, else an extension's.
func specFor(language string) (serverSpec, bool) {
	if s, ok := builtinSpec(language); ok {
		return s, true
	}
	if l, ok := extensionLanguage(language); ok && len(l.Candidates) > 0 {
		return serverSpec{Language: l.Language, Candidates: l.Candidates, Install: l.Install}, true
	}
	return serverSpec{}, false
}

func builtinSpec(language string) (serverSpec, bool) {
	for _, s := range specs {
		if s.Language == language {
			return s, true
		}
	}
	return serverSpec{}, false
}

// ServerBinaries lists the binaries tried for a language's server, in the
// order they are tried, so the tool check reports the one that would start.
func ServerBinaries(language string) []string {
	s, _ := specFor(language)
	out := make([]string, 0, len(s.Candidates))
	for _, c := range s.Candidates {
		out = append(out, c[0])
	}
	return out
}

// resolveCommand picks the first installed candidate; lookPath is injectable for tests.
func (s serverSpec) resolveCommand(lookPath func(string) (string, error)) ([]string, bool) {
	for _, c := range s.Candidates {
		if path, err := lookPath(c[0]); err == nil {
			return append([]string{path}, c[1:]...), true
		}
	}
	return nil, false
}

var defaultLookPath = exec.LookPath
