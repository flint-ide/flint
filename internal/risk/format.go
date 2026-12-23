package risk

import (
	"bytes"
	"encoding/json"
	"go/scanner"
	"go/token"
	"path"
	"slices"
	"strings"
)

// lineSyntax are languages where the start and end of a line may gain or lose
// spaces without a change of meaning, and what in a file rules that out: the
// start of a string that goes over several lines.
var lineSyntax = map[string]struct {
	strings []string
	// indent: the indentation has a meaning.
	indent bool
}{
	".js": {strings: []string{"`"}}, ".jsx": {strings: []string{"`"}}, ".mjs": {strings: []string{"`"}}, ".cjs": {strings: []string{"`"}},
	".ts": {strings: []string{"`"}}, ".tsx": {strings: []string{"`"}}, ".mts": {strings: []string{"`"}}, ".cts": {strings: []string{"`"}},
	".css": {}, ".java": {strings: []string{`"""`}}, ".cs": {strings: []string{`"""`, `@"`, `@$"`}},
	".py": {strings: []string{`"""`, `'''`}, indent: true},
}

// formattingOnly: the two texts mean the same. It is only said where Flint can
// tell: Go and JSON exactly, other languages when no line changed but for
// spaces around it and blank lines.
func formattingOnly(file, before, after string) bool {
	ext := path.Ext(file)
	switch ext {
	case ".go":
		a, ok := goTokens(before)
		b, okB := goTokens(after)
		return ok && okB && slices.Equal(a, b)
	case ".json":
		var a, b bytes.Buffer
		return json.Compact(&a, []byte(before)) == nil && json.Compact(&b, []byte(after)) == nil && bytes.Equal(a.Bytes(), b.Bytes())
	}
	syntax, ok := lineSyntax[ext]
	// A line that ends in "\" goes on: spaces after it would change that.
	if !ok || strings.Contains(before+after, "\\\n") ||
		slices.ContainsFunc(syntax.strings, func(s string) bool { return strings.Contains(before+after, s) }) {
		return false
	}
	lines := func(text string) []string {
		var out []string
		for l := range strings.SplitSeq(text, "\n") {
			if l = strings.TrimRight(l, " \t"); !syntax.indent {
				l = strings.TrimLeft(l, " \t")
			}
			if strings.TrimSpace(l) != "" {
				out = append(out, l)
			}
		}
		return out
	}
	return slices.Equal(lines(before), lines(after))
}

type goToken struct {
	tok token.Token
	lit string
}

// goTokens are the tokens of Go source, comments included; ok is false when
// spaces and blank lines may matter after all: a source that doesn't scan, or
// one with directives or cgo, where a blank line decides what a comment is for.
func goTokens(src string) ([]goToken, bool) {
	if strings.Contains(src, "//go:") || strings.Contains(src, "+build") || strings.Contains(src, `import "C"`) {
		return nil, false
	}
	var s scanner.Scanner
	fset := token.NewFileSet()
	ok := true
	s.Init(fset.AddFile("", fset.Base(), len(src)), []byte(src), func(token.Position, string) { ok = false }, scanner.ScanComments)
	var out []goToken
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			return out, ok
		}
		if tok == token.SEMICOLON {
			lit = "" // written, or the end of the line
		}
		if tok == token.COMMENT {
			lit = strings.TrimRight(lit, " \t")
		}
		out = append(out, goToken{tok, lit})
	}
}
