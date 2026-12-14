package syntax

// HTML tokenizes HTML like @codemirror/lang-html in Flint's theme: tag
// brackets ("<", "</", ">", "/>") are Punct, tag names Plain (the theme has
// no colour for them), attribute names Property, "=" Punct, attribute
// values String, comments Comment, entities (&amp;) String, and
// <!DOCTYPE> and <?…?> Plain. <script> contents are tokenized as
// JavaScript (unless its type attribute names another language, then they
// are Plain) and <style> contents as CSS, across lines, like the web
// editor's mixed-language parser. The XML flavour (NewXML) has no embedded
// languages and case-sensitive names.
type HTML struct {
	XML bool
}

// NewHTML returns an incremental highlighter for HTML source.
func NewHTML() *Incremental { return NewIncremental(HTML{}) }

// NewXML returns an incremental highlighter for XML source.
func NewXML() *Incremental { return NewIncremental(HTML{XML: true}) }

// State: bits 0-3 the mode, bits 4-5 what the open tag is (script, style,
// script of another language), bits 6.. the embedded tokenizer's state.
const (
	htText    = 0
	htComment = 1
	htTag     = 2 // inside "<tag …" between attributes
	htDQ      = 3 // inside a "…" attribute value
	htSQ      = 4 // inside a '…' attribute value
	htScript  = 5
	htStyle   = 6
	htPI      = 7 // inside <? … ?> or <!DOCTYPE …>
	htRaw     = 8 // inside a <script> of another language: Plain

	htKindScript = 1
	htKindStyle  = 2
	htKindOther  = 3

	htShift = 6
)

// TokenizeLine implements Tokenizer.
func (h HTML) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	mode := int(st & 15)
	kind := int(st >> 4 & 3)
	inner := st >> htShift
	i := 0
	entityKind := String
	if h.XML {
		entityKind = Number
	}
	pack := func() State { return State(mode) | State(kind)<<4 | inner<<htShift }

	// the value of a type="…" attribute decides what a script holds
	var attrName string

	for i < len(s) || (i == 0 && len(s) == 0 && (mode == htScript || mode == htStyle)) {
		switch mode {
		case htComment:
			k := indexFrom(s, i, "-->")
			if k < 0 {
				l.add(i, len(s), Comment)
				return l.out, pack()
			}
			l.add(i, k+3, Comment)
			i, mode = k+3, htText
		case htPI:
			k := indexByteFrom(s, i, '>')
			if k < 0 {
				return l.out, pack()
			}
			i, mode = k+1, htText
		case htDQ, htSQ:
			q := byte('"')
			if mode == htSQ {
				q = '\''
			}
			k := indexByteFrom(s, i, q)
			if k < 0 {
				l.add(i, len(s), String)
				return l.out, pack()
			}
			l.add(i, k+1, String)
			if attrName == "type" && kind == htKindScript && !scriptTypeIsJS(s[i:k]) {
				kind = htKindOther
			}
			i, mode = k+1, htTag
		case htScript, htStyle:
			end := len(s)
			closing := "</script"
			if mode == htStyle {
				closing = "</style"
			}
			if k := indexFold(s, i, closing); k >= 0 {
				end = k
			}
			if end > i || i == 0 {
				from := len(l.out)
				var ns State
				if mode == htScript {
					l.out, ns = (JS{JSX: false}).TokenizeLine(s[i:end], inner, l.out)
				} else {
					l.out, ns = (CSS{}).TokenizeLine(s[i:end], inner, l.out)
				}
				l.addShifted(from, i)
				inner = ns
			}
			if end == len(s) {
				return l.out, pack()
			}
			i, mode, inner, kind = end, htText, 0, 0
		case htRaw:
			k := indexFold(s, i, "</script")
			if k < 0 {
				return l.out, pack()
			}
			i, mode = k, htText
		case htTag:
			c := s[i]
			switch {
			case isSpace(c):
				i++
			case c == '>' || (c == '/' && i+1 < len(s) && s[i+1] == '>'):
				e := i + 1
				if c == '/' {
					e++
				}
				l.add(i, e, Punct)
				i = e
				mode = htText
				if c == '>' && !h.XML {
					switch kind {
					case htKindScript:
						mode = htScript
					case htKindStyle:
						mode = htStyle
					case htKindOther:
						mode = htRaw
					}
				}
				kind, inner = 0, 0
			case c == '=':
				l.add(i, i+1, Punct)
				i++
			case c == '"' || c == '\'':
				if c == '"' {
					mode = htDQ
				} else {
					mode = htSQ
				}
				l.add(i, i+1, String)
				i++
			default:
				e := i
				for e < len(s) && !isSpace(s[e]) && s[e] != '=' && s[e] != '>' && !(s[e] == '/' && e+1 < len(s) && s[e+1] == '>') && s[e] != '"' && s[e] != '\'' {
					e++
				}
				if e == i {
					e++
				}
				name := s[i:e]
				n := skipSpaces(s, e)
				if n < len(s) && s[n] == '=' {
					attrName = lowerASCII(name)
					l.add(i, e, Property)
				} else {
					attrName = ""
					l.add(i, e, Property)
				}
				i = e
			}
		default: // htText
			c := s[i]
			switch {
			case c == '<' && hasPrefix(s, i, "<!--"):
				k := indexFrom(s, i+4, "-->")
				if k < 0 {
					l.add(i, len(s), Comment)
					mode, i = htComment, len(s)
				} else {
					l.add(i, k+3, Comment)
					i = k + 3
				}
			case c == '<' && i+1 < len(s) && (s[i+1] == '!' || s[i+1] == '?'):
				mode = htPI
				i += 2
			case c == '<' && i+1 < len(s) && (isLetter(s[i+1]) || s[i+1] == '/' || s[i+1] == '_'):
				e := i + 1
				if s[e] == '/' {
					e++
				}
				l.add(i, e, Punct)
				ne := e
				for ne < len(s) && !isSpace(s[ne]) && s[ne] != '>' && s[ne] != '/' {
					ne++
				}
				name := s[e:ne]
				kind = 0
				if !h.XML && e == i+1 {
					switch lowerASCII(name) {
					case "script":
						kind = htKindScript
					case "style":
						kind = htKindStyle
					}
				}
				attrName = ""
				i, mode = ne, htTag
			case c == '&':
				e := i + 1
				for e < len(s) && (isLetter(s[e]) || isDigit(s[e]) || s[e] == '#') {
					e++
				}
				if e > i+1 && e < len(s) && s[e] == ';' {
					l.add(i, e+1, entityKind)
					i = e + 1
				} else {
					i++
				}
			default:
				i++
			}
		}
	}
	return l.out, pack()
}

// scriptTypeIsJS reports whether a <script type="…"> value is JavaScript.
func scriptTypeIsJS(v string) bool {
	switch lowerASCII(v) {
	case "", "module", "text/javascript", "application/javascript", "text/babel", "text/jsx", "application/ecmascript", "text/ecmascript":
		return true
	}
	return false
}
