package markdown

import (
	"bufio"
	"bytes"
	stdhtml "html"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// md is internal/preview's parser: GitHub-flavoured Markdown (tables, task
// lists, strikethrough, autolinks) with automatic heading ids. Raw HTML is
// never rendered (internal/preview doesn't set html.WithUnsafe), so the
// model has no HTML nodes either.
var md = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithAutoHeadingID()),
)

// Parse parses src into a Doc.
func Parse(src string) *Doc {
	b := []byte(src)
	root := md.Parser().Parse(text.NewReader(b))
	p := &parser_{src: b}
	p.lineStarts = append(p.lineStarts, 0)
	for i, c := range b {
		if c == '\n' {
			p.lineStarts = append(p.lineStarts, i+1)
		}
	}
	d := &Doc{}
	p.doc = d
	d.Blocks = p.blocks(root)
	return d
}

type parser_ struct {
	src        []byte
	lineStarts []int
	doc        *Doc
}

// lineOf returns the 1-based source line of the node's first text.
func (p *parser_) lineOf(n ast.Node) int {
	off := firstOffset(n)
	if off < 0 {
		return 0
	}
	lo, hi := 0, len(p.lineStarts)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if p.lineStarts[mid] <= off {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo + 1
}

func firstOffset(n ast.Node) int {
	if l := n.Lines(); l != nil && l.Len() > 0 {
		return l.At(0).Start
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if t, ok := c.(*ast.Text); ok {
			return t.Segment.Start
		}
		if off := firstOffset(c); off >= 0 {
			return off
		}
	}
	return -1
}

func (p *parser_) blocks(parent ast.Node) []Block {
	var out []Block
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		if b := p.block(n); b != nil {
			out = append(out, b)
		}
	}
	return out
}

func (p *parser_) block(n ast.Node) Block {
	switch n := n.(type) {
	case *ast.Heading:
		h := &Heading{Level: n.Level, Line: p.lineOf(n), Inlines: p.inlines(n, style{})}
		if id, ok := n.AttributeString("id"); ok {
			if b, ok := id.([]byte); ok {
				h.ID = string(b)
			}
		}
		p.doc.Headings = append(p.doc.Headings, h)
		return h
	case *ast.Paragraph:
		return &Paragraph{Line: p.lineOf(n), Inlines: p.inlines(n, style{})}
	case *ast.TextBlock:
		return &Paragraph{Line: p.lineOf(n), Tight: true, Inlines: p.inlines(n, style{})}
	case *ast.FencedCodeBlock:
		lang := ""
		if l := n.Language(p.src); l != nil {
			lang = strings.ToLower(string(l))
		}
		return &CodeBlock{Line: p.lineOf(n), Lang: lang, Text: p.codeText(n)}
	case *ast.CodeBlock:
		return &CodeBlock{Line: p.lineOf(n), Text: p.codeText(n)}
	case *ast.Blockquote:
		return &Quote{Blocks: p.blocks(n)}
	case *ast.List:
		l := &List{Ordered: n.IsOrdered(), Start: n.Start, Tight: n.IsTight}
		for it := n.FirstChild(); it != nil; it = it.NextSibling() {
			item := Item{Blocks: p.blocks(it)}
			if tb := firstTaskBox(it); tb != nil {
				item.Task = Unchecked
				if tb.IsChecked {
					item.Task = Checked
				}
			}
			l.Items = append(l.Items, item)
		}
		return l
	case *extast.Table:
		return p.table(n)
	case *ast.ThematicBreak:
		return &Rule{}
	}
	// HTML blocks (not rendered), link reference definitions (not in the AST)
	// and extension blocks we don't know are dropped.
	return nil
}

func firstTaskBox(item ast.Node) *extast.TaskCheckBox {
	first := item.FirstChild()
	if first == nil {
		return nil
	}
	if tb, ok := first.FirstChild().(*extast.TaskCheckBox); ok {
		return tb
	}
	return nil
}

func (p *parser_) codeText(n ast.Node) string {
	var b strings.Builder
	lines := n.Lines()
	for i := 0; i < lines.Len(); i++ {
		s := lines.At(i)
		b.Write(s.Value(p.src))
	}
	return strings.TrimSuffix(strings.ReplaceAll(b.String(), "\r\n", "\n"), "\n")
}

func (p *parser_) table(n *extast.Table) Block {
	t := &Table{}
	for _, a := range n.Alignments {
		switch a {
		case extast.AlignLeft:
			t.Align = append(t.Align, AlignLeft)
		case extast.AlignCenter:
			t.Align = append(t.Align, AlignCenter)
		case extast.AlignRight:
			t.Align = append(t.Align, AlignRight)
		default:
			t.Align = append(t.Align, AlignDefault)
		}
	}
	cells := func(row ast.Node) [][]Inline {
		var out [][]Inline
		for c := row.FirstChild(); c != nil; c = c.NextSibling() {
			out = append(out, p.inlines(c, style{}))
		}
		return out
	}
	for r := n.FirstChild(); r != nil; r = r.NextSibling() {
		if _, ok := r.(*extast.TableHeader); ok {
			t.Head = cells(r)
		} else {
			t.Rows = append(t.Rows, cells(r))
		}
	}
	return t
}

// style is the inline style inherited while walking.
type style struct {
	bold, italic, strike bool
	link                 string
}

func (s style) inline(kind InlineKind, text string) Inline {
	return Inline{Kind: kind, Text: text, Bold: s.bold, Italic: s.italic, Strike: s.strike, Link: s.link}
}

// inlines flattens the inline children of n into styled runs.
func (p *parser_) inlines(n ast.Node, st style) []Inline {
	var out []Inline
	add := func(in Inline) {
		// Merge neighbouring text of the same style.
		if in.Kind == Text && len(out) > 0 {
			last := &out[len(out)-1]
			if last.Kind == Text && last.Bold == in.Bold && last.Italic == in.Italic && last.Strike == in.Strike && last.Link == in.Link {
				last.Text += in.Text
				return
			}
		}
		out = append(out, in)
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch c := c.(type) {
		case *ast.Text:
			add(st.inline(Text, p.plain(c.Segment.Value(p.src))))
			if c.HardLineBreak() {
				add(st.inline(Break, ""))
			} else if c.SoftLineBreak() {
				add(st.inline(Text, " "))
			}
		case *ast.String:
			add(st.inline(Text, string(c.Value)))
		case *ast.CodeSpan:
			var b bytes.Buffer
			for k := c.FirstChild(); k != nil; k = k.NextSibling() {
				if t, ok := k.(*ast.Text); ok {
					b.Write(t.Segment.Value(p.src))
				}
			}
			add(st.inline(Code, strings.ReplaceAll(b.String(), "\n", " ")))
		case *ast.Emphasis:
			s := st
			if c.Level >= 2 {
				s.bold = true
			} else {
				s.italic = true
			}
			out = append(out, p.inlines(c, s)...)
		case *extast.Strikethrough:
			s := st
			s.strike = true
			out = append(out, p.inlines(c, s)...)
		case *ast.Link:
			s := st
			s.link = ""
			if dest := p.dest(c.Destination); !dangerous(dest) {
				s.link = dest
			}
			out = append(out, p.inlines(c, s)...)
		case *ast.AutoLink:
			url := string(c.URL(p.src))
			s := st
			if !dangerous(url) {
				s.link = url
			}
			add(s.inline(Text, string(c.Label(p.src))))
		case *ast.Image:
			in := st.inline(Image, p.altText(c))
			in.Src = p.dest(c.Destination)
			out = append(out, in)
		case *extast.TaskCheckBox, *ast.RawHTML:
			// The box is Item.Task; raw HTML isn't rendered.
		default:
			out = append(out, p.inlines(c, st)...)
		}
	}
	return out
}

// altText is an image's alt text: the plain text of its children.
func (p *parser_) altText(n ast.Node) string {
	var b strings.Builder
	var walk func(ast.Node)
	walk = func(n ast.Node) {
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			switch c := c.(type) {
			case *ast.Text:
				b.WriteString(p.plain(c.Segment.Value(p.src)))
				if c.SoftLineBreak() || c.HardLineBreak() {
					b.WriteByte(' ')
				}
			case *ast.String:
				b.Write(c.Value)
			default:
				walk(c)
			}
		}
	}
	walk(n)
	return b.String()
}

// plain resolves backslash escapes and character references in source text
// the way goldmark's HTML writer does, and returns the plain characters.
func (p *parser_) plain(v []byte) string {
	var buf bytes.Buffer
	w := bufio.NewWriter(&buf)
	html.DefaultWriter.Write(w, v)
	w.Flush()
	return stdhtml.UnescapeString(buf.String())
}

// dest resolves escapes and references in a link destination.
func (p *parser_) dest(v []byte) string {
	return string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(v))))
}

// dangerous reports whether a link target has a scheme goldmark's HTML
// renderer refuses ("javascript:", "vbscript:", "file:", "data:").
func dangerous(dest string) bool { return html.IsDangerousURL([]byte(dest)) }
