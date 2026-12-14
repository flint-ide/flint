package markdown

import (
	"strings"

	"flint/nativeui/editor/syntax"
)

// fenceAliases maps fence info words that aren't a language id or a file
// extension of nativeui/editor/syntax (ForFile) to its language ids.
var fenceAliases = map[string]string{
	"golang": syntax.LangGo, "py": syntax.LangPython, "python3": syntax.LangPython,
	"js": syntax.LangJavaScript, "node": syntax.LangJavaScript, "ts": syntax.LangTypeScript,
	"jsonc": syntax.LangJSON, "yml": syntax.LangYAML, "md": syntax.LangMarkdown,
	"sh": syntax.LangShell, "bash": syntax.LangShell, "zsh": syntax.LangShell, "console": syntax.LangShell,
	"make": syntax.LangShell, "makefile": syntax.LangShell,
	"proto": syntax.LangProto, "proto3": syntax.LangProto, "rs": syntax.LangRust,
	"docker": syntax.LangDockerfile, "dockerfile": syntax.LangDockerfile,
	"go.mod": syntax.LangGoMod, "gomod": syntax.LangGoMod, "ini": syntax.LangProperties, "env": syntax.LangProperties,
	"rest": syntax.LangHTTP, "xhtml": syntax.LangHTML, "svg": syntax.LangXML,
}

// DefaultHighlight returns the highlighter for a fence language (the first
// word of the info string), or nil when nativeui/editor/syntax has none: the
// language ids of syntax.LanguageOf ("go", "python", "javascript", …), their
// usual aliases ("golang", "py", "js", "bash", "yml", …) and file
// extensions ("rs", "tsx", "toml", …).
func DefaultHighlight(lang string) syntax.Highlighter {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang == "" {
		return nil
	}
	if id, ok := fenceAliases[lang]; ok {
		lang = id
	}
	if t := syntax.TokenizerFor(lang); t != nil {
		return syntax.NewIncremental(t)
	}
	if h := syntax.ForFile("x." + lang); h != (syntax.None{}) {
		return h
	}
	return nil
}
