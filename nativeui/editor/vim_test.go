package editor

import (
	"strings"
	"testing"

	"gioui.org/io/key"

	"flint/nativeui/editor/buffer"
)

// vimHarness is an editor in Vim mode at the start of txt.
func vimHarness(t *testing.T, txt string) (*harness, *[]string) {
	h := newHarness(t, txt)
	var modes []string
	h.ed.Hooks.VimMode = func(l string) { modes = append(modes, l) }
	h.ed.SetVimMode(true)
	h.frame()
	return h, &modes
}

// vim types keys one by one, a frame each; <Esc>, <CR>, <BS> and <C-x>
// are sent as key events.
func (h *harness) vim(keys string) {
	for keys != "" {
		if strings.HasPrefix(keys, "<") {
			if i := strings.IndexByte(keys, '>'); i > 0 {
				name := keys[:i+1]
				keys = keys[i+1:]
				switch name {
				case "<Esc>":
					h.key(key.NameEscape, 0)
				case "<CR>":
					h.key(key.NameReturn, 0)
				case "<BS>":
					h.key(key.NameDeleteBackward, 0)
				default:
					if strings.HasPrefix(name, "<C-") {
						h.key(key.Name(strings.ToUpper(name[3:4])), key.ModCtrl)
					}
				}
				continue
			}
		}
		r := []rune(keys)[0]
		keys = keys[len(string(r)):]
		h.typeText(string(r))
		h.frame()
	}
}

func (h *harness) head() buffer.Pos { return h.ed.doc.PrimaryCursor().Head }

func TestVimModesAndStatus(t *testing.T) {
	h, modes := vimHarness(t, "hello world\nsecond line\n")
	if got := h.ed.VimModeLabel(); got != "NORMAL" {
		t.Fatalf("mode %q", got)
	}
	h.vim("i")
	if h.ed.VimModeLabel() != "INSERT" {
		t.Fatalf("i: %q", h.ed.VimModeLabel())
	}
	h.vim("ab")
	if h.line(0) != "abhello world" {
		t.Fatalf("insert: %q", h.line(0))
	}
	h.vim("<Esc>")
	if h.ed.VimModeLabel() != "NORMAL" || h.head() != (buffer.Pos{Col: 1}) {
		t.Fatalf("esc: %q %v", h.ed.VimModeLabel(), h.head())
	}
	h.vim("v")
	if h.ed.VimModeLabel() != "VISUAL" {
		t.Fatal(h.ed.VimModeLabel())
	}
	h.vim("<Esc>V")
	if h.ed.VimModeLabel() != "VISUAL LINE" {
		t.Fatal(h.ed.VimModeLabel())
	}
	h.vim("<Esc>R")
	if h.ed.VimModeLabel() != "REPLACE" {
		t.Fatal(h.ed.VimModeLabel())
	}
	h.vim("XY<Esc>")
	if h.line(0) != "aXYello world" {
		t.Fatalf("replace: %q", h.line(0))
	}
	want := "NORMAL INSERT NORMAL VISUAL NORMAL VISUAL LINE NORMAL REPLACE NORMAL"
	if got := strings.Join(*modes, " "); got != want {
		t.Fatalf("reported %q, want %q", got, want)
	}
	h.ed.SetVimMode(false)
	if h.ed.VimModeLabel() != "" || (*modes)[len(*modes)-1] != "" {
		t.Fatalf("off: %q", *modes)
	}
}

func TestVimMotions(t *testing.T) {
	h, _ := vimHarness(t, "func main() {\n\tfoo(bar, baz)\n}\n\nlast word here\n")
	steps := []struct {
		keys string
		want buffer.Pos
	}{
		{"w", buffer.Pos{Line: 0, Col: 5}},
		{"w", buffer.Pos{Line: 0, Col: 9}},
		{"e", buffer.Pos{Line: 0, Col: 10}},
		{"b", buffer.Pos{Line: 0, Col: 9}},
		{"$", buffer.Pos{Line: 0, Col: 12}},
		{"0", buffer.Pos{Line: 0, Col: 0}},
		{"j^", buffer.Pos{Line: 1, Col: 1}},
		{"fb", buffer.Pos{Line: 1, Col: 5}},
		{";", buffer.Pos{Line: 1, Col: 10}},
		{",", buffer.Pos{Line: 1, Col: 5}},
		{"tz", buffer.Pos{Line: 1, Col: 11}},
		{"F(", buffer.Pos{Line: 1, Col: 4}},
		{"%", buffer.Pos{Line: 1, Col: 13}},
		{"G", buffer.Pos{Line: 5, Col: 0}},
		{"gg", buffer.Pos{Line: 0, Col: 0}},
		{"3G", buffer.Pos{Line: 2, Col: 0}},
		{"}", buffer.Pos{Line: 3, Col: 0}},
		{"{", buffer.Pos{Line: 0, Col: 0}},
		{"2w", buffer.Pos{Line: 0, Col: 9}},
		{"ge", buffer.Pos{Line: 0, Col: 8}},
		{"W", buffer.Pos{Line: 0, Col: 12}},
		{"B", buffer.Pos{Line: 0, Col: 5}},
		{"4j", buffer.Pos{Line: 4, Col: 5}},
		{"k", buffer.Pos{Line: 3, Col: 0}},
	}
	for _, s := range steps {
		h.vim(s.keys)
		if h.head() != s.want {
			t.Fatalf("%q: at %v, want %v", s.keys, h.head(), s.want)
		}
	}
}

func TestVimOperators(t *testing.T) {
	cases := []struct {
		text, keys, want string
	}{
		{"one two three", "dw", "two three"},
		{"one two three", "2dw", "three"},
		{"one two three", "d2w", "three"},
		{"one two three", "wcwX<Esc>", "one X three"},
		{"one two three", "wciwY<Esc>", "one Y three"},
		{"one two three", "wdaw", "one three"},
		{"one two three", "de", " two three"},
		{"one two three", "d$", ""},
		{"one two three", "wD", "one "},
		{"one two three", "3x", " two three"},
		{"one two three", "$X", "one two thre"},
		{"a\nb\nc\nd", "jdd", "a\nc\nd"},
		{"a\nb\nc\nd", "2dd", "c\nd"},
		{"a\nb\nc\nd", "Gdd", "a\nb\nc"},
		{"a\nb\nc\nd", "dj", "c\nd"},
		{"a\nb\nc", "yyp", "a\na\nb\nc"},
		{"a\nb\nc", "jyyP", "a\nb\nb\nc"},
		{"ab", "ylp", "aab"},
		{"f(a, b)", "fadi(", "f()"},
		{"f(a, b)", "fada(", "f"},
		{"x := \"hi there\"", "fhci\"yo<Esc>", "x := \"yo\""},
		{"foo bar", "~~", "FOo bar"},
		{"foo bar", "gUiw", "FOO bar"},
		{"FOO bar", "guu", "foo bar"},
		{"foo\n\tbar", ">>", "\tfoo\n\tbar"},
		{"\tfoo", "<<", "foo"},
		{"a b", "rx", "x b"},
		{"a\nb", "J", "a b"},
		{"abc", "sX<Esc>", "Xbc"},
		{"abc def", "Sz<Esc>", "z"},
		{"abc def", "wCz<Esc>", "abc z"},
		{"x 7 y", "<C-a>", "x 8 y"},
		{"x 7 y", "3<C-x>", "x 4 y"},
		{"one\ntwo", "otri<Esc>", "one\ntri\ntwo"},
		{"one\ntwo", "Otri<Esc>", "tri\none\ntwo"},
		{"one", "Ax<Esc>Iy<Esc>", "yonex"},
		{"one", "ax<Esc>", "oxne"},
	}
	for _, c := range cases {
		h, _ := vimHarness(t, c.text)
		h.vim(c.keys)
		if got := h.ed.Text(); got != c.want {
			t.Errorf("%q on %q: got %q, want %q", c.keys, c.text, got, c.want)
		}
	}
}

func TestVimVisual(t *testing.T) {
	h, _ := vimHarness(t, "one two\nthree\nfour")
	h.vim("vlld")
	if h.line(0) != " two" {
		t.Fatalf("vlld: %q", h.line(0))
	}
	h.vim("jVd")
	if h.ed.Text() != " two\nfour" {
		t.Fatalf("Vd: %q", h.ed.Text())
	}
	h.vim("ggVjy")
	if r, _ := h.ed.VimRegister('"'); r != " two\nfour\n" {
		t.Fatalf("Vjy: %q", r)
	}
	h.vim("gg0wviwU")
	if h.line(0) != " TWO" {
		t.Fatalf("viwU: %q", h.line(0))
	}
	h.vim("vo")
	// "o" swaps the ends: the selection stays.
	if c := h.ed.doc.PrimaryCursor(); c.Empty() {
		t.Fatal("vo lost the selection")
	}
	h.vim("<Esc>")
	if h.ed.VimModeLabel() != "NORMAL" {
		t.Fatal(h.ed.VimModeLabel())
	}
}

func TestVimRegistersUndoRepeat(t *testing.T) {
	h, _ := vimHarness(t, "alpha\nbeta\ngamma\n")
	h.vim("\"ayyj\"byy")
	h.vim("G\"ap\"bp")
	if h.ed.Text() != "alpha\nbeta\ngamma\n\nalpha\nbeta" {
		t.Fatalf("register puts: %q", h.ed.Text())
	}
	if r, _ := h.ed.VimRegister('a'); r != "alpha\n" {
		t.Fatalf("register a: %q", r)
	}
	h2, _ := vimHarness(t, "one two three four")
	h2.vim("dw..")
	if h2.ed.Text() != "four" {
		t.Fatalf("dw..: %q", h2.ed.Text())
	}
	h2.vim("u")
	if h2.ed.Text() != "three four" {
		t.Fatalf("u: %q", h2.ed.Text())
	}
	h2.vim("<C-r>")
	if h2.ed.Text() != "four" {
		t.Fatalf("C-r: %q", h2.ed.Text())
	}
	h3, _ := vimHarness(t, "a1\na2\na3")
	h3.vim("ciwxy<Esc>j0.j0.")
	if h3.ed.Text() != "xy\nxy\nxy" {
		t.Fatalf("ciw + .: %q", h3.ed.Text())
	}
}

func TestVimSearchAndEx(t *testing.T) {
	h, _ := vimHarness(t, "foo bar\nbaz foo\nfoo\n")
	h.vim("/foo<CR>")
	if h.head() != (buffer.Pos{Line: 1, Col: 4}) {
		t.Fatalf("/foo: %v", h.head())
	}
	if ms := h.ed.vimSearchMatches(0, 3); len(ms) != 3 {
		t.Fatalf("highlighted %d", len(ms))
	}
	h.vim("n")
	if h.head() != (buffer.Pos{Line: 2}) {
		t.Fatalf("n: %v", h.head())
	}
	h.vim("N")
	if h.head() != (buffer.Pos{Line: 1, Col: 4}) {
		t.Fatalf("N: %v", h.head())
	}
	h.vim("gg*")
	if h.head() != (buffer.Pos{Line: 1, Col: 4}) {
		t.Fatalf("*: %v", h.head())
	}
	h.vim(":noh<CR>")
	if ms := h.ed.vimSearchMatches(0, 3); len(ms) != 0 {
		t.Fatal(":noh kept highlights")
	}
	h.vim(":%s/foo/qux/g<CR>")
	if h.ed.Text() != "qux bar\nbaz qux\nqux\n" {
		t.Fatalf(":s: %q", h.ed.Text())
	}
	h.vim(":2<CR>")
	if h.head().Line != 1 {
		t.Fatalf(":2: %v", h.head())
	}
	h.vim(":1,2s/(q)ux/\\1X/<CR>")
	if h.ed.Text() != "qX bar\nbaz qX\nqux\n" {
		t.Fatalf(":s groups: %q", h.ed.Text())
	}
	h.vim(":u<CR>")
	if h.ed.Text() != "qux bar\nbaz qux\nqux\n" {
		t.Fatalf(":u: %q", h.ed.Text())
	}
	// :w and :q go to the host only from a file editor (lib/vimFacet.ts).
	var ran []string
	h.ed.Hooks.VimCommand = func(c string) { ran = append(ran, c) }
	h.vim(":w<CR>")
	if len(ran) != 0 || !strings.Contains(h.ed.vim.notice, "Only file and scratchpad") {
		t.Fatalf(":w without file commands: %v %q", ran, h.ed.vim.notice)
	}
	h.ed.SetVimFileCommands(true)
	h.vim(":w<CR>:wq<CR>:x<CR>:q<CR>")
	if strings.Join(ran, " ") != "write wq xit quit" {
		t.Fatalf("ex: %v", ran)
	}
	h.vim(":bogus<CR>")
	if !strings.Contains(h.ed.vim.notice, "Not an editor command") {
		t.Fatalf("notice %q", h.ed.vim.notice)
	}
	if h.ed.panelHeight() == 0 {
		t.Fatal("the notice should show in the panel")
	}
}

func TestVimEscFallsThrough(t *testing.T) {
	h, _ := vimHarness(t, "abc")
	h.ed.OpenSearch()
	h.frame()
	h.ed.Focus()
	h.frame()
	h.vim("<Esc>")
	if h.ed.SearchOpen() {
		t.Fatal("Esc in normal mode should reach the search panel (vim.js handleEsc)")
	}
	// Ctrl-[ leaves insert mode.
	h.vim("i")
	h.key("[", key.ModCtrl)
	if h.ed.VimModeLabel() != "NORMAL" {
		t.Fatal(h.ed.VimModeLabel())
	}
}
