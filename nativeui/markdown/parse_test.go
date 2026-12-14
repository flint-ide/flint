package markdown

import (
	"reflect"
	"strings"
	"testing"
)

func para(t *testing.T, b Block) *Paragraph {
	t.Helper()
	p, ok := b.(*Paragraph)
	if !ok {
		t.Fatalf("block is %T, want *Paragraph", b)
	}
	return p
}

func TestParseHeadings(t *testing.T) {
	// The source of previewFiles.test.ts "finds heading lines outside code fences".
	src := strings.Join([]string{"# One", "text", "```", "# not a heading", "```", "Two", "===", "", "## Three", "- item", "---"}, "\n")
	d := Parse(src)
	var lines []int
	var ids []string
	for _, h := range d.Headings {
		lines = append(lines, h.Line)
		ids = append(ids, h.ID)
	}
	if !reflect.DeepEqual(lines, []int{1, 6, 9}) {
		t.Errorf("heading lines = %v, want [1 6 9]", lines)
	}
	if !reflect.DeepEqual(ids, []string{"one", "two", "three"}) {
		t.Errorf("heading ids = %v", ids)
	}
	if d.Headings[0].Level != 1 || d.Headings[2].Level != 2 {
		t.Errorf("levels = %d %d", d.Headings[0].Level, d.Headings[2].Level)
	}
	// "---" after a list item is a rule, not a setext underline of the item.
	if _, ok := d.Blocks[len(d.Blocks)-1].(*Rule); !ok {
		t.Errorf("last block is %T, want *Rule", d.Blocks[len(d.Blocks)-1])
	}
}

func TestHeadingAt(t *testing.T) {
	hs := []*Heading{{Line: 1}, {Line: 6}, {Line: 9}}
	for _, c := range []struct{ line, want int }{{7, 1}, {1, 0}, {20, 2}, {0, -1}} {
		if got := headingAt(hs, c.line); got != c.want {
			t.Errorf("headingAt(%d) = %d, want %d", c.line, got, c.want)
		}
	}
	if headingAt([]*Heading{{Line: 3}, {Line: 6}}, 1) != -1 {
		t.Error("before the first heading must be -1")
	}
}

func TestParseHeadingsInsideContainers(t *testing.T) {
	d := Parse("> # In quote\n\n- # In list\n")
	if len(d.Headings) != 2 || d.Headings[0].Line != 1 || d.Headings[1].Line != 3 {
		t.Fatalf("headings = %+v", d.Headings)
	}
}

func TestParseInlineStyles(t *testing.T) {
	d := Parse("a **b** *c* ***d*** ~~e~~ `f` [g](https://x.dev) h\nsoft  \nhard")
	p := para(t, d.Blocks[0])
	var got []string
	for _, in := range p.Inlines {
		s := in.Text
		if in.Bold {
			s += "|b"
		}
		if in.Italic {
			s += "|i"
		}
		if in.Strike {
			s += "|s"
		}
		if in.Kind == Code {
			s += "|code"
		}
		if in.Kind == Break {
			s = "<br>"
		}
		if in.Link != "" {
			s += "|" + in.Link
		}
		got = append(got, s)
	}
	want := []string{"a ", "b|b", " ", "c|i", " ", "d|b|i", " ", "e|s", " ", "f|code", " ", "g|https://x.dev", " h soft", "<br>", "hard"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("inlines:\n got %q\nwant %q", got, want)
	}
}

func TestParseEscapesAndEntities(t *testing.T) {
	d := Parse(`\*not\* &amp; &lt;b&gt; &copy; &#35; a < b "q"`)
	p := para(t, d.Blocks[0])
	got := ""
	for _, in := range p.Inlines {
		got += in.Text
	}
	if want := `*not* & <b> © # a < b "q"`; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
}

func TestParseLinks(t *testing.T) {
	d := Parse("[ok](rel/a.md#x) [js](javascript:alert(1)) [vb](vbscript:x) [f](file:///etc/passwd) [d](data:text/html;base64,AAAA) <https://auto.dev/x> https://bare.dev/y www.example.com")
	p := para(t, d.Blocks[0])
	links := map[string]string{}
	for _, in := range p.Inlines {
		if in.Kind == Text && strings.TrimSpace(in.Text) != "" {
			links[strings.TrimSpace(in.Text)] = in.Link
		}
	}
	for text, want := range map[string]string{
		"ok": "rel/a.md#x", "js": "", "vb": "", "f": "", "d": "",
		"https://auto.dev/x": "https://auto.dev/x", "https://bare.dev/y": "https://bare.dev/y", "www.example.com": "http://www.example.com",
	} {
		if got, ok := links[text]; !ok || got != want {
			t.Errorf("link %q = %q (present %v), want %q", text, got, ok, want)
		}
	}
}

func TestParseImages(t *testing.T) {
	d := Parse("![alt *text*](<a b.png> \"t\") [![badge](https://img.shields.io/x.svg)](https://x.dev)")
	p := para(t, d.Blocks[0])
	var imgs []Inline
	for _, in := range p.Inlines {
		if in.Kind == Image {
			imgs = append(imgs, in)
		}
	}
	if len(imgs) != 2 {
		t.Fatalf("images = %+v", p.Inlines)
	}
	if imgs[0].Src != "a b.png" || imgs[0].Text != "alt text" {
		t.Errorf("alt = %q", imgs[0].Text)
	}
	if imgs[1].Src != "https://img.shields.io/x.svg" || imgs[1].Link != "https://x.dev" {
		t.Errorf("badge = %+v", imgs[1])
	}
}

func TestParseCode(t *testing.T) {
	d := Parse("```Go title\nfmt.Println(1)\n\n\treturn\n```\n\n    indented\n    two\n")
	c1, ok := d.Blocks[0].(*CodeBlock)
	if !ok || c1.Lang != "go" || c1.Text != "fmt.Println(1)\n\n\treturn" || c1.Line != 2 {
		t.Errorf("fenced = %+v", d.Blocks[0])
	}
	c2, ok := d.Blocks[1].(*CodeBlock)
	if !ok || c2.Lang != "" || c2.Text != "indented\ntwo" {
		t.Errorf("indented = %+v", d.Blocks[1])
	}
}

func TestParseLists(t *testing.T) {
	d := Parse("3. a\n4. b\n   - [x] done\n   - [ ] open\n\n* tight\n* tight2\n\n- loose\n\n- loose2\n")
	ol := d.Blocks[0].(*List)
	if !ol.Ordered || ol.Start != 3 || len(ol.Items) != 2 || !ol.Tight {
		t.Fatalf("ordered list = %+v", ol)
	}
	nested := ol.Items[1].Blocks[1].(*List)
	if nested.Ordered || nested.Items[0].Task != Checked || nested.Items[1].Task != Unchecked {
		t.Errorf("task items = %+v", nested.Items)
	}
	// The box is not part of the text.
	if txt := para(t, nested.Items[0].Blocks[0]).Inlines[0].Text; txt != "done" {
		t.Errorf("task text = %q", txt)
	}
	if !para(t, nested.Items[0].Blocks[0]).Tight {
		t.Error("tight item text must be Tight")
	}
	tight := d.Blocks[1].(*List)
	loose := d.Blocks[2].(*List)
	if !tight.Tight || loose.Tight {
		t.Errorf("tight = %v, loose.Tight = %v", tight.Tight, loose.Tight)
	}
	if para(t, loose.Items[0].Blocks[0]).Tight {
		t.Error("loose item paragraph must not be Tight")
	}
}

func TestParseTable(t *testing.T) {
	d := Parse("| L | C | R | D |\n|:--|:-:|--:|---|\n| a | `b` | **c** | d |\n| 1 |\n")
	tb := d.Blocks[0].(*Table)
	if !reflect.DeepEqual(tb.Align, []Align{AlignLeft, AlignCenter, AlignRight, AlignDefault}) {
		t.Errorf("align = %v", tb.Align)
	}
	if len(tb.Head) != 4 || len(tb.Rows) != 2 {
		t.Fatalf("table = %d head cells, %d rows", len(tb.Head), len(tb.Rows))
	}
	if tb.Rows[0][1][0].Kind != Code || !tb.Rows[0][2][0].Bold {
		t.Errorf("row 0 = %+v", tb.Rows[0])
	}
}

func TestParseQuoteRuleAndDroppedHTML(t *testing.T) {
	d := Parse("> a\n>\n> > b\n\n***\n\n<div>raw</div>\n\ninline <b>raw</b> html\n\n[ref]: https://x.dev\n")
	q := d.Blocks[0].(*Quote)
	if len(q.Blocks) != 2 {
		t.Fatalf("quote = %+v", q)
	}
	if _, ok := q.Blocks[1].(*Quote); !ok {
		t.Errorf("nested = %T", q.Blocks[1])
	}
	if _, ok := d.Blocks[1].(*Rule); !ok {
		t.Errorf("rule = %T", d.Blocks[1])
	}
	if len(d.Blocks) != 3 {
		t.Fatalf("blocks = %d, want quote, rule and the paragraph (HTML block and definition dropped)", len(d.Blocks))
	}
	got := ""
	for _, in := range para(t, d.Blocks[2]).Inlines {
		got += in.Text
	}
	if got != "inline raw html" {
		t.Errorf("raw inline html: %q", got)
	}
}

func TestParseEmpty(t *testing.T) {
	d := Parse("")
	if len(d.Blocks) != 0 || len(d.Headings) != 0 {
		t.Errorf("empty = %+v", d)
	}
}
