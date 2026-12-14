package syntax

// CSS tokenizes CSS like @codemirror/lang-css in Flint's theme: at-rules and
// !important are Keyword, property names and [attribute] names Property,
// .classes and :pseudo-classes/::elements Type, #ids Definition, numbers
// Number (their units stay Plain), value keywords (auto, red, solid, …)
// Number (the web theme's atom colour), function calls in values Keyword
// (Callee), strings and url(…) contents String, comments Comment, and
// punctuation and selector combinators Punct. Tag names, #colors and
// --variables are Plain, as in the web editor. Blocks are tracked with a
// small stack so declarations are told from nested rules.
type CSS struct{}

// NewCSS returns an incremental highlighter for CSS source.
func NewCSS() *Incremental { return NewIncremental(CSS{}) }

const (
	cssComment = 1
	cssValue   = 2
)

// at-rules whose block holds rules, not declarations
var cssNesting = wordSet(`media supports layer container keyframes -webkit-keyframes -moz-keyframes document scope
starting-style`)

var cssQueryWords = wordSet("and or not only screen print all")

// TokenizeLine implements Tokenizer.
func (CSS) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	i := 0
	stk := stackState(st >> 2)
	inValue := st&cssValue != 0
	pack := func(comment bool) State {
		r := State(stk) << 2
		if comment {
			r |= cssComment
		}
		if inValue {
			r |= cssValue
		}
		return r
	}
	if st&cssComment != 0 {
		k := indexFrom(s, 0, "*/")
		if k < 0 {
			l.add(0, len(s), Comment)
			return l.out, st
		}
		l.add(0, k+2, Comment)
		i = k + 2
	}
	atRule := false
	nest := false
	inAttr := false
	parens := 0
	for i < len(s) {
		c := s[i]
		decl := stk.depth() > 0 && !stk.top()
		switch {
		case isSpace(c):
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			k := indexFrom(s, i+2, "*/")
			if k < 0 {
				l.add(i, len(s), Comment)
				return l.out, pack(true)
			}
			l.add(i, k+2, Comment)
			i = k + 2
		case c == '"' || c == '\'':
			i, _ = l.quoted(i, c, true, false, false, String)
		case c == '{':
			l.add(i, i+1, Punct)
			stk = stk.push(atRule && nest)
			atRule, nest, inValue = false, false, false
			i++
		case c == '}':
			l.add(i, i+1, Punct)
			stk = stk.pop()
			atRule, nest, inValue = false, false, false
			i++
		case c == ';':
			l.add(i, i+1, Punct)
			atRule, nest, inValue = false, false, false
			i++
		case c == '(':
			parens++
			l.add(i, i+1, Punct)
			i++
		case c == ')':
			parens = max(parens-1, 0)
			l.add(i, i+1, Punct)
			i++
		case c == '[':
			inAttr = true
			l.add(i, i+1, Punct)
			i++
		case c == ']':
			inAttr = false
			l.add(i, i+1, Punct)
			i++
		case c == '@':
			e := cssIdentEnd(s, i+1)
			l.add(i, e, Keyword)
			atRule = true
			nest = cssNesting[lowerASCII(s[i+1:e])]
			i = e
		case c == '!':
			e := skipSpaces(s, i+1)
			if hasPrefixFold(s, e, "important") {
				l.add(i, e+9, Keyword)
				i = e + 9
			} else {
				l.add(i, i+1, Punct)
				i++
			}
		case c == '#':
			e := cssIdentEnd(s, i+1)
			if !inValue && !atRule && e > i+1 {
				l.add(i, e, Definition)
			}
			i = max(e, i+1)
		case c == '.' && i+1 < len(s) && !isDigit(s[i+1]):
			e := cssIdentEnd(s, i+1)
			if !inValue && e > i+1 {
				l.add(i, e, Type)
				i = e
			} else {
				l.add(i, i+1, Punct)
				i++
			}
		case c == ':' && (!decl || !inValue) && !(decl && cssIsProperty(s, i)):
			// pseudo-class or pseudo-element
			e := i + 1
			if e < len(s) && s[e] == ':' {
				e++
			}
			e2 := cssIdentEnd(s, e)
			if e2 > e && !inValue && parens == 0 {
				l.add(i, e2, Type)
				i = e2
			} else {
				l.add(i, i+1, Punct)
				i++
			}
		case c == ':':
			l.add(i, i+1, Punct)
			inValue = decl
			i++
		case isDigit(c) || ((c == '.' || c == '-' || c == '+') && i+1 < len(s) && (isDigit(s[i+1]) || (s[i+1] == '.' && i+2 < len(s) && isDigit(s[i+2])))):
			e := i
			if c == '-' || c == '+' {
				e++
			}
			for e < len(s) && isDigit(s[e]) {
				e++
			}
			if e < len(s) && s[e] == '.' && e+1 < len(s) && isDigit(s[e+1]) {
				e++
				for e < len(s) && isDigit(s[e]) {
					e++
				}
			}
			if e < len(s) && (s[e] == 'e' || s[e] == 'E') && e+1 < len(s) && (isDigit(s[e+1]) || ((s[e+1] == '-' || s[e+1] == '+') && e+2 < len(s) && isDigit(s[e+2]))) {
				e += 2
				for e < len(s) && isDigit(s[e]) {
					e++
				}
			}
			l.add(i, e, Number)
			// unit
			i = e
			if i < len(s) && s[i] == '%' {
				i++
			} else {
				i = cssIdentEnd(s, i)
			}
		case isIdentStart(c) || c == '-' || c == '\\':
			e := cssIdentEnd(s, i)
			if e == i {
				e = i + 1
			}
			w := s[i:e]
			if w == "-" { // an operator in calc()
				l.add(i, e, Punct)
				i = e
				continue
			}
			n := skipSpaces(s, e)
			isCall := n == e && n < len(s) && s[n] == '('
			switch {
			case isCall && lowerASCII(w) == "url" && (inValue || atRule):
				l.add(i, e, Keyword)
				i = cssURL(&l, e)
				continue
			case inAttr:
				l.add(i, e, Property)
			case decl && !inValue && n < len(s) && s[n] == ':' && cssIsProperty(s, n):
				l.add(i, e, Property)
			case inValue:
				switch {
				case isCall:
					l.add(i, e, Keyword)
				case len(w) >= 2 && w[0] == '-' && w[1] == '-':
					// custom property reference: Plain
				default:
					l.add(i, e, Number)
				}
			case atRule:
				lw := lowerASCII(w)
				switch {
				case cssQueryWords[lw] || lw == "from" || lw == "to":
					l.add(i, e, Keyword)
				case parens > 0 && n < len(s) && s[n] == ':':
					l.add(i, e, Property)
				}
			case !decl && (lowerASCII(w) == "from" || lowerASCII(w) == "to") && stk.depth() > 0:
				l.add(i, e, Keyword)
			}
			i = e
		case c == '>' || c == '+' || c == '~' || c == '*' || c == '&' || c == '|' || c == '=' || c == '^' || c == '$' || c == ',' || c == '/':
			l.add(i, i+1, Punct)
			i++
		default:
			i++
		}
	}
	return l.out, pack(false)
}

// cssIsProperty reports whether the ":" at s[colon] in a declaration block
// ends a property name rather than starting a pseudo-class of a nested
// selector: there is no "{" later on the line.
func cssIsProperty(s string, colon int) bool {
	return indexByteFrom(s, colon, '{') < 0
}

func cssIdentEnd(s string, i int) int {
	for i < len(s) {
		c := s[i]
		switch {
		case isIdent(c) || c == '-':
			i++
		case c == '\\' && i+1 < len(s):
			i += 2
		default:
			return i
		}
	}
	return i
}

// cssURL lexes the "(…)" after url when its content isn't quoted.
func cssURL(l *lexer, i int) int {
	s := l.s
	l.add(i, i+1, Punct)
	j := skipSpaces(s, i+1)
	if j < len(s) && (s[j] == '"' || s[j] == '\'') {
		return i + 1
	}
	e := j
	for e < len(s) && s[e] != ')' {
		e++
	}
	l.add(j, e, String)
	return e
}
