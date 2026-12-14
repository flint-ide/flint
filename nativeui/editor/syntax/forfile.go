package syntax

import "strings"

// Language ids, as returned by LanguageOf.
const (
	LangGo         = "go"
	LangPython     = "python"
	LangJavaScript = "javascript" // .js, .jsx (with JSX)
	LangModule     = "mjs"        // .mjs (JavaScript without JSX)
	LangTypeScript = "typescript" // .ts
	LangTSX        = "tsx"
	LangJSON       = "json"
	LangYAML       = "yaml"
	LangMarkdown   = "markdown"
	LangHTML       = "html"
	LangCSS        = "css"
	LangSQL        = "sql"
	LangShell      = "shell"
	LangGoMod      = "gomod"
	LangTOML       = "toml"
	LangProto      = "protobuf"
	LangProperties = "properties"
	LangXML        = "xml"
	LangRust       = "rust"
	LangHTTP       = "http"
	LangDockerfile = "dockerfile"
)

// byExtension mirrors byExtension in frontend/src/lib/language.ts (keys are
// lower-case extensions without the dot).
var byExtension = map[string]string{
	"go": LangGo, "py": LangPython,
	"js": LangJavaScript, "jsx": LangJavaScript, "mjs": LangModule, "ts": LangTypeScript, "tsx": LangTSX,
	"json": LangJSON, "yaml": LangYAML, "yml": LangYAML, "md": LangMarkdown, "html": LangHTML, "css": LangCSS,
	"sql": LangSQL, "sh": LangShell, "mk": LangShell, "bash": LangShell, "zsh": LangShell,
	"mod": LangGoMod, "toml": LangTOML, "proto": LangProto, "env": LangProperties, "ini": LangProperties,
	"xml": LangXML, "rs": LangRust, "http": LangHTTP, "rest": LangHTTP,
}

// byName mirrors byName in language.ts (exact, case-sensitive base names).
var byName = map[string]string{
	"Dockerfile": LangDockerfile, ".env": LangProperties,
	"go.mod": LangGoMod, "go.work": LangGoMod, "go.sum": LangGoMod,
	"Makefile": LangShell, "makefile": LangShell, "GNUmakefile": LangShell,
	".gitignore": LangShell, ".dockerignore": LangShell,
	".npmrc": LangProperties, ".editorconfig": LangProperties,
}

// extensionOf returns the lower-case extension of a path ("" if none), like
// extensionOf in language.ts: a leading dot alone is not an extension.
func extensionOf(path string) string {
	base := path[strings.LastIndexByte(path, '/')+1:]
	dot := strings.LastIndexByte(base, '.')
	if dot > 0 {
		return strings.ToLower(base[dot+1:])
	}
	return ""
}

// LanguageOf returns the id of the language Flint's web editor highlights
// path with (languageFor in frontend/src/lib/language.ts: the exact file
// name first, then Dockerfile* and .env* prefixes, then the extension), or
// "" when it has none. Languages that extensions contribute are not known
// here.
func LanguageOf(path string) string {
	base := path[strings.LastIndexByte(path, '/')+1:]
	if id, ok := byName[base]; ok {
		return id
	}
	if strings.HasPrefix(base, "Dockerfile") {
		return LangDockerfile
	}
	if strings.HasPrefix(base, ".env") {
		return LangProperties
	}
	return byExtension[extensionOf(path)]
}

// TokenizerFor returns the tokenizer of a language id, nil for an unknown one.
func TokenizerFor(lang string) Tokenizer {
	switch lang {
	case LangGo:
		return Go{}
	case LangPython:
		return Python{}
	case LangJavaScript:
		return JS{JSX: true}
	case LangModule:
		return JS{}
	case LangTypeScript:
		return JS{TS: true}
	case LangTSX:
		return JS{TS: true, JSX: true}
	case LangJSON:
		return JSON{}
	case LangYAML:
		return YAML{}
	case LangMarkdown:
		return Markdown{}
	case LangHTML:
		return HTML{}
	case LangXML:
		return HTML{XML: true}
	case LangCSS:
		return CSS{}
	case LangSQL:
		return SQL{}
	case LangShell:
		return Shell{}
	case LangGoMod:
		return GoMod{}
	case LangTOML:
		return TOML{}
	case LangProto:
		return Proto{}
	case LangProperties:
		return Properties{}
	case LangRust:
		return Rust{}
	case LangHTTP:
		return HTTP{}
	case LangDockerfile:
		return Dockerfile{}
	}
	return nil
}

// ForFile returns a new Highlighter for the file name or path, choosing the
// language like the web editor does; None for files without a language.
func ForFile(name string) Highlighter {
	if t := TokenizerFor(LanguageOf(name)); t != nil {
		return NewIncremental(t)
	}
	return None{}
}
