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
	// Language groups file types served by one server process ("ruby").
	Language string
	// Label is the language's name for people ("Ruby").
	Label string
	// Extensions map a lower-case extension with the dot to the LSP languageId.
	Extensions map[string]string
	// Filenames map an exact file name to the LSP languageId.
	Filenames map[string]string
	// Candidates are tried in order; the first one on PATH wins.
	Candidates [][]string
	// Install is a hint shown when no candidate is installed.
	Install string
	// Trust is why the server needs a trusted folder (it runs the folder's
	// code, a tool the folder names, or fetches what the folder names);
	// "" runs it anywhere.
	Trust string
	// ToolByID: an extension's debugger, test runner and decoration sets
	// refer to a file by its LSP languageId ("c", "shellscript"), not by the
	// server language ("cpp", "bash"), because one server serves several ids.
	ToolByID bool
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
	{Language: "go", Label: "Go", Extensions: ext("go", ".go"), Candidates: [][]string{{"gopls"}}, Install: "go install golang.org/x/tools/gopls@latest"},
	{
		Language: "typescript", Label: "TypeScript and JavaScript",
		Extensions: merge(
			ext("typescript", ".ts", ".mts", ".cts"), ext("typescriptreact", ".tsx"),
			ext("javascript", ".js", ".mjs", ".cjs"), ext("javascriptreact", ".jsx")),
		Candidates: [][]string{{"vtsls", "--stdio"}, {"typescript-language-server", "--stdio"}},
		Install:    "npm i -g @vtsls/language-server   (or typescript-language-server typescript)",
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
	// clangd runs no compiler (Flint never passes --query-driver), but it
	// takes compile flags from the folder's compile_commands.json and
	// .clangd, and a flag such as -fplugin or -Xclang -load could load
	// code: it needs trust.
	{
		Language: "cpp", Label: "C and C++", ToolByID: true,
		Extensions: merge(ext("c", ".c", ".h"), ext("cpp", ".cc", ".cpp", ".cxx", ".hh", ".hpp", ".hxx")),
		Candidates: [][]string{{"clangd"}},
		Install:    "brew install llvm   (or apt install clangd)",
		Trust:      "clangd takes compile flags from the folder's compile_commands.json and .clangd",
	},
	{
		Language: "java", Label: "Java", Extensions: ext("java", ".java"), Candidates: [][]string{{"jdtls"}},
		Install: "brew install jdtls   (or download from download.eclipse.org/jdtls)",
		Trust:   "jdtls imports the folder by running its Gradle or Maven build",
	},
	{
		Language: "csharp", Label: "C#", Extensions: ext("csharp", ".cs"),
		Candidates: [][]string{{"csharp-ls"}, {"OmniSharp", "-lsp"}},
		Install:    "dotnet tool install --global csharp-ls",
		Trust:      "the C# language server evaluates the folder's MSBuild project files",
	},
	{
		Language: "kotlin", Label: "Kotlin", Extensions: ext("kotlin", ".kt", ".kts"),
		Candidates: [][]string{{"kotlin-lsp", "--stdio"}, {"kotlin-language-server"}},
		Install:    "brew install JetBrains/utils/kotlin-lsp   (or kotlin-language-server)",
		Trust:      "the Kotlin language server runs the folder's Gradle build",
	},
	{
		Language: "swift", Label: "Swift", Extensions: ext("swift", ".swift"), Candidates: [][]string{{"sourcekit-lsp"}},
		Install: "comes with Xcode and the Swift toolchain (swift.org/install)",
		Trust:   "sourcekit-lsp builds the folder's package, which runs its Package.swift",
	},
	{
		Language: "ruby", Label: "Ruby", Extensions: ext("ruby", ".rb", ".rake", ".gemspec", ".ru"),
		Filenames:  ext("ruby", "Gemfile", "Rakefile"),
		Candidates: [][]string{{"ruby-lsp"}, {"solargraph", "stdio"}},
		Install:    "gem install ruby-lsp",
		Trust:      "the Ruby language server loads the folder's Gemfile with Bundler",
	},
	{
		Language: "php", Label: "PHP", Extensions: ext("php", ".php"),
		Candidates: [][]string{{"intelephense", "--stdio"}, {"phpactor", "language-server"}},
		Install:    "npm i -g intelephense   (or install phpactor)",
		Trust:      "the PHP language server may run tools the folder's .phpactor.json names",
	},
	{
		Language: "zig", Label: "Zig", Extensions: ext("zig", ".zig", ".zon"), Candidates: [][]string{{"zls"}},
		Install: "brew install zls   (or see zigtools.org)",
		Trust:   "zls runs the folder's build.zig",
	},
	{
		Language: "lua", Label: "Lua", Extensions: ext("lua", ".lua"), Candidates: [][]string{{"lua-language-server"}},
		Install: "brew install lua-language-server",
		Trust:   "lua-language-server loads plugins the folder's .luarc.json names",
	},
	// bash-language-server parses files and may run the user's own shellcheck.
	{
		Language: "bash", Label: "Bash", ToolByID: true, Extensions: ext("shellscript", ".sh", ".bash"),
		Filenames:  ext("shellscript", ".bashrc", ".bash_profile", ".bash_aliases"),
		Candidates: [][]string{{"bash-language-server", "start"}},
		Install:    "npm i -g bash-language-server",
	},
	{
		Language: "yaml", Label: "YAML", Extensions: ext("yaml", ".yaml", ".yml"),
		Candidates: [][]string{{"yaml-language-server", "--stdio"}},
		Install:    "npm i -g yaml-language-server",
		Trust:      "the YAML language server downloads the schemas the folder's files name",
	},
	{
		Language: "toml", Label: "TOML", Extensions: ext("toml", ".toml"),
		Candidates: [][]string{{"taplo", "lsp", "stdio"}},
		Install:    "cargo install taplo-cli --locked --features lsp   (or brew install taplo)",
		Trust:      "the TOML language server downloads the schemas the folder's files name",
	},
}

// builtinByExt and builtinByFilename index specs by file type. A test checks
// that no file type is claimed twice.
var builtinByExt, builtinByFilename = indexSpecs()

type fileKind struct {
	language, languageID string
	toolByID             bool
}

// toolLanguage is the id extension tools know the file's language by.
func (k fileKind) toolLanguage() string {
	if k.toolByID {
		return k.languageID
	}
	return k.language
}

func indexSpecs() (byExt, byName map[string]fileKind) {
	byExt, byName = map[string]fileKind{}, map[string]fileKind{}
	for _, s := range specs {
		for e, id := range s.Extensions {
			byExt[e] = fileKind{s.Language, id, s.ToolByID}
		}
		for f, id := range s.Filenames {
			byName[f] = fileKind{s.Language, id, s.ToolByID}
		}
	}
	return byExt, byName
}

// builtinFor finds Flint's own language for path; an exact file name beats
// an extension.
func builtinFor(path string) (fileKind, bool) {
	if k, ok := builtinByFilename[filepath.Base(path)]; ok {
		return k, true
	}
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
