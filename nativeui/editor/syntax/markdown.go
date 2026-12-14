package syntax

// Markdown tokenizes Markdown like @codemirror/lang-markdown in Flint's
// theme: heading text is Keyword (the "#" marks stay Plain), link text,
// URLs, autolinks, bare http(s) links and entities are String, [labels] of
// reference definitions and the info string of a code fence are Definition,
// <!-- comments --> are Comment, and inline HTML tags get the HTML colours
// (Punct brackets, Property attributes, String values). Emphasis, strong,
// code (inline and fenced), quotes, lists and escapes are Plain, because the
// theme gives them no colour (it only bolds or italicizes them, which this
// package can't express). Fenced code is not highlighted in its language:
// the web editor's markdown() has no codeLanguages either.
//
// Gaps: setext headings (a line followed by === or ---) and indented code
// blocks need the neighbouring lines; link text that spans lines is only
// coloured on its first line; emphasis is not parsed.
type Markdown struct{}

// NewMarkdown returns an incremental highlighter for Markdown source.
func NewMarkdown() *Incremental { return NewIncremental(Markdown{}) }

// State: bits 0-1 the mode (0 normal, 1 inside a ``` fence, 2 inside a ~~~
// fence, 3 inside an HTML comment); bits 2.. the length of the opening fence.
const (
	mdNormal  = 0
	mdBackt   = 1
	mdTilde   = 2
	mdComment = 3
)

// TokenizeLine implements Tokenizer.
func (Markdown) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	switch st & 3 {
	case mdBackt, mdTilde:
		ch := byte('`')
		if st&3 == mdTilde {
			ch = '~'
		}
		i := skipSpaces(s, 0)
		n := 0
		for i+n < len(s) && s[i+n] == ch {
			n++
		}
		if i <= 3 && n >= int(st>>2) && skipSpaces(s, i+n) >= len(s) {
			return l.out, mdNormal // closing fence
		}
		return l.out, st
	case mdComment:
		k := indexFrom(s, 0, "-->")
		if k < 0 {
			l.add(0, len(s), Comment)
			return l.out, st
		}
		l.add(0, k+3, Comment)
		return mdInline(&l, k+3)
	}
	ind := skipSpaces(s, 0)
	// opening fence
	if ind <= 3 && ind < len(s) && (s[ind] == '`' || s[ind] == '~') {
		ch := s[ind]
		n := 0
		for ind+n < len(s) && s[ind+n] == ch {
			n++
		}
		info := skipSpaces(s, ind+n)
		if n >= 3 && (ch == '~' || indexByteFrom(s, info, '`') < 0) {
			if info < len(s) {
				e := info
				for e < len(s) && !isSpace(s[e]) {
					e++
				}
				l.add(info, e, Definition)
			}
			m := State(mdBackt)
			if ch == '~' {
				m = mdTilde
			}
			return l.out, m | State(n)<<2
		}
	}
	// ATX heading
	if ind <= 3 && ind < len(s) && s[ind] == '#' {
		n := 0
		for ind+n < len(s) && s[ind+n] == '#' {
			n++
		}
		if n <= 6 && (ind+n >= len(s) || isSpace(s[ind+n])) {
			a := skipSpaces(s, ind+n)
			e := len(s)
			for e > a && isSpace(s[e-1]) {
				e--
			}
			// closing sequence of #s
			k := e
			for k > a && s[k-1] == '#' {
				k--
			}
			if k < e && (k == a || isSpace(s[k-1])) {
				e = k
				for e > a && isSpace(s[e-1]) {
					e--
				}
			}
			l.add(a, e, Keyword)
			return l.out, mdNormal
		}
	}
	// reference definition: [label]: url "title"
	if ind <= 3 && ind < len(s) && s[ind] == '[' {
		if k := indexByteFrom(s, ind, ']'); k > ind+1 && k+1 < len(s) && s[k+1] == ':' {
			l.add(ind, k+1, Definition)
			j := skipSpaces(s, k+2)
			e := j
			for e < len(s) && !isSpace(s[e]) {
				e++
			}
			l.add(j, e, String)
			if t := skipSpaces(s, e); t < len(s) && (s[t] == '"' || s[t] == '\'' || s[t] == '(') {
				l.add(t, len(s), String)
			}
			return l.out, mdNormal
		}
	}
	return mdInline(&l, 0)
}

// mdInline highlights the inline syntax of the line from i.
func mdInline(l *lexer, i int) ([]Span, State) {
	s := l.s
	var noClose map[int]bool // backtick run lengths with no closing run after some point
	for i < len(s) {
		c := s[i]
		switch {
		case c == '\\':
			i = min(i+2, len(s))
		case c == '`':
			n := 0
			for i+n < len(s) && s[i+n] == '`' {
				n++
			}
			// inline code: up to a run of the same length; Plain
			j := i + n
			found := false
			for j < len(s) && !noClose[n] {
				if s[j] != '`' {
					j++
					continue
				}
				m := 0
				for j+m < len(s) && s[j+m] == '`' {
					m++
				}
				if m == n {
					found = true
					j += m
					break
				}
				j += m
			}
			if found {
				i = j
			} else {
				if noClose == nil {
					noClose = map[int]bool{}
				}
				noClose[n] = true
				i += n
			}
		case c == '<':
			i = mdAngle(l, i)
			if i < 0 { // an unterminated comment
				return l.out, mdComment
			}
		case c == '&':
			e := i + 1
			for e < len(s) && (isLetter(s[e]) || isDigit(s[e]) || s[e] == '#') {
				e++
			}
			if e > i+1 && e < len(s) && s[e] == ';' && e-i <= 32 {
				l.add(i, e+1, String)
				i = e + 1
			} else {
				i++
			}
		case c == '!' && i+1 < len(s) && s[i+1] == '[':
			i = mdLink(l, i+1, true)
		case c == '[':
			i = mdLink(l, i, false)
		case c == 'h' && (hasPrefix(s, i, "http://") || hasPrefix(s, i, "https://")) && (i == 0 || !isIdent(s[i-1])):
			e := i
			for e < len(s) && !isSpace(s[e]) && s[e] != '<' {
				e++
			}
			for e > i && strings5(s[e-1]) {
				e--
			}
			l.add(i, e, String)
			i = max(e, i+1)
		default:
			i++
		}
	}
	return l.out, mdNormal
}

// strings5 reports trailing punctuation a bare link doesn't include.
func strings5(c byte) bool {
	switch c {
	case '.', ',', ':', ';', '!', '?', ')', '*', '_', '~', '\'', '"':
		return true
	}
	return false
}

// mdAngle handles "<" at s[i]: an autolink, an HTML comment or an HTML tag.
// It returns the index after it, or -1 when an HTML comment is left open.
func mdAngle(l *lexer, i int) int {
	s := l.s
	if hasPrefix(s, i, "<!--") {
		k := indexFrom(s, i+4, "-->")
		if k < 0 {
			l.add(i, len(s), Comment)
			return -1
		}
		l.add(i, k+3, Comment)
		return k + 3
	}
	k := indexByteFrom(s, i, '>')
	if k < 0 || i+1 >= len(s) {
		return i + 1
	}
	body := s[i+1 : k]
	// autolink: <scheme:...> or <a@b.c>
	if isAutolink(body) {
		l.add(i, k+1, String)
		return k + 1
	}
	if isLetter(s[i+1]) || s[i+1] == '/' {
		for _, c := range []byte(body) {
			if c == '<' {
				return i + 1
			}
		}
		// the tag, with the HTML tokenizer's colours
		var sub []Span
		sub, _ = (HTML{}).TokenizeLine(s[i:k+1], htText, nil)
		for _, sp := range sub {
			l.add(int(sp.Start)+i, int(sp.End)+i, sp.Kind)
		}
		return k + 1
	}
	return i + 1
}

func isAutolink(b string) bool {
	if b == "" {
		return false
	}
	colon, at := -1, -1
	for i := 0; i < len(b); i++ {
		switch {
		case isSpace(b[i]) || b[i] == '<':
			return false
		case b[i] == ':' && colon < 0:
			colon = i
		case b[i] == '@' && at < 0:
			at = i
		}
	}
	return (colon >= 2 && isLetter(b[0])) || (at > 0 && at < len(b)-1)
}

// mdLinkScan bounds the length of link text looked for.
const mdLinkScan = 2000

// mdLink handles "[" at s[i]: when "](url)" or "][ref]" follows on this line
// the text is String and so is the url; otherwise the bracket is Plain.
func mdLink(l *lexer, i int, image bool) int {
	s := l.s
	depth := 0
	k := -1
	// link text is searched for in at most mdLinkScan bytes, so a line of
	// "[" can't make the scan quadratic
	for j := i; j < len(s) && j < i+mdLinkScan; j++ {
		switch s[j] {
		case '\\':
			j++
		case '`':
			// skip inline code
			if e := indexByteFrom(s, j+1, '`'); e > 0 {
				j = e
			}
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				k = j
			}
		}
		if k >= 0 {
			break
		}
	}
	if k < 0 {
		return i + 1
	}
	if k+1 < len(s) && s[k+1] == '(' {
		// url, then an optional title, up to the matching ")"
		e := k + 2
		par := 1
		for e < len(s) && e < k+2+mdLinkScan && par > 0 {
			switch s[e] {
			case '\\':
				e++
			case '(':
				par++
			case ')':
				par--
			}
			e++
		}
		if par == 0 {
			l.add(i+1, k, String)
			inner := s[k+2 : e-1]
			us := k + 2 + (len(inner) - len(trimLeft(inner)))
			ue := us
			if us < e-1 && s[us] == '<' {
				for ue < e-1 && s[ue] != '>' {
					ue++
				}
				us++
			} else {
				for ue < e-1 && !isSpace(s[ue]) {
					ue++
				}
			}
			l.add(us, ue, String)
			if t := skipSpaces(s, ue); t < e-1 && t > ue && (s[t] == '"' || s[t] == '\'' || s[t] == '(') {
				l.add(t, e-1, String)
			}
			return e
		}
	}
	if k+1 < len(s) && s[k+1] == '[' {
		if r := indexByteFrom(s, k+2, ']'); r >= 0 {
			l.add(i+1, k, String)
			l.add(k+2, r, Definition)
			return r + 1
		}
	}
	_ = image
	return i + 1
}

func trimLeft(s string) string {
	for len(s) > 0 && isSpace(s[0]) {
		s = s[1:]
	}
	return s
}
