package prtext

import (
	"regexp"
	"slices"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"

	"flint/internal/cli"
	"flint/internal/redact"
	"flint/internal/textsafe"
)

// localPath is a path of somebody's computer that is not in the task's
// folders. What stands before it is kept: "src/home/x" is no such path.
var localPath = regexp.MustCompile(`(^|[^\w./~-])(?:/(?:home|Users)/[^\s/]+|/(?:root|tmp|private|var/folders)/|[A-Za-z]:[\\/])\S*`)

// quote is s, which Flint did not write, on one line in a code span: redacted,
// without local folders and hidden characters, and at most n characters long.
func (w *writer) quote(s string, n int) string {
	for _, f := range w.folders {
		if f != "" {
			s = strings.NewReplacer(f+"/", "", f+`\`, "").Replace(s)
		}
	}
	s = redact.String(localPath.ReplaceAllString(s, "$1[local path]"))
	s = cli.Cut(strings.Join(strings.Fields(textsafe.Plain(s)), " "), n)
	if s == "" {
		return "(empty)"
	}
	// A span ends at a run of as many backticks as it began with.
	fence := strings.Repeat("`", longestRun(s)+1)
	if len(fence) > 1 {
		s = " " + s + " " // Markdown takes one space off each end
	}
	return fence + s + fence
}

var md = goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser()

// tag is an opening or closing HTML tag. closed are the elements GitHub keeps
// that hold what follows them until they are closed.
var (
	tag    = regexp.MustCompile(`<(/?)([A-Za-z][A-Za-z0-9]*)[^>]*>`)
	closed = []string{
		"a", "abbr", "b", "bdo", "blockquote", "caption", "cite", "code", "dd", "del", "details", "dfn", "div", "dl", "dt", "em", "figure", "figcaption",
		"h1", "h2", "h3", "h4", "h5", "h6", "i", "ins", "kbd", "li", "mark", "ol", "picture", "pre", "q", "rp", "rt", "ruby", "s", "samp", "small", "span",
		"strike", "strong", "sub", "summary", "sup", "table", "tbody", "td", "tfoot", "th", "thead", "time", "tr", "tt", "ul", "var",
	}
)

// standsAlone reports whether the part of body from at on is read as Markdown
// of its own, not as part of what is before it.
func standsAlone(body string, at int) bool {
	src := []byte(body)
	doc := md.Parse(text.NewReader(src))
	alone := false
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if n.Kind() == ast.KindHeading && n.Lines().Len() > 0 && n.Lines().At(0).Start > at {
			alone = true
		}
	}
	if !alone {
		return false
	}
	var html strings.Builder
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.HTMLBlock:
			html.Write(n.Lines().Value(src))
			if n.HasClosure() {
				html.Write(n.ClosureLine.Value(src))
			}
		case *ast.RawHTML:
			html.Write(n.Segments.Value(src))
		}
		return ast.WalkContinue, nil
	})
	open := map[string]int{}
	for _, m := range tag.FindAllStringSubmatch(html.String(), -1) {
		name := strings.ToLower(m[2])
		switch {
		case !slices.Contains(closed, name):
		case m[1] == "":
			open[name]++
		case open[name] > 0:
			open[name]--
		}
	}
	for _, n := range open {
		if n > 0 {
			return false
		}
	}
	return true
}
