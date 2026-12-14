package syntax

// JS tokenizes JavaScript, JSX, TypeScript and TSX the way
// @codemirror/lang-javascript colours them in Flint's theme: keywords of
// every sort (control, operator, definition, module) are Keyword; true,
// false, null and super are Number (the web theme's bool/null/atom colour);
// calls are Function; "x." members are Property (Function when called);
// names after let/const/var are Definition, after function Function, after
// class (and TypeScript's interface/type/enum) Type; escapes inside strings
// stay Plain as in the web editor's theme. Template literals nest (${ }
// inside ${ }) across lines, and a "/" starts a regular expression when the
// previous token can't end an operand.
type JS struct {
	TS  bool // TypeScript type names and keywords
	JSX bool // <Tag attr="x"> elements
}

// NewJS returns an incremental highlighter for JS/TS source.
func NewJS(ts, jsx bool) *Incremental { return NewIncremental(JS{TS: ts, JSX: jsx}) }

const (
	jsNormal  = 0
	jsBlock   = 1
	jsTmpl    = 2
	jsModeMsk = 3
)

var jsKeywords = wordSet(`break case catch continue debugger default delete do else finally for if in instanceof new
return switch throw try typeof void while with yield await of
let var const using function class extends import export from as
get set async static this defer satisfies`)

var tsKeywords = wordSet(`type enum interface implements namespace module declare abstract global public private protected
readonly override is keyof unique infer asserts`)

var jsAtoms = wordSet("true false null super")

var tsTypes = wordSet(`string number boolean any unknown never object symbol bigint undefined`)

// TokenizeLine implements Tokenizer.
func (j JS) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	mode := int(st) & jsModeMsk
	stk := stackState(st >> 2)
	i := 0

	// Previous significant token: 'n' none or operator-like (an expression
	// may start), 'o' operand (ident, number, string, ')', ']'), 'd' dot.
	prev := byte('n')
	prevWord := ""
	// the brackets open on this line: '(' '[' '{', or 'k' for the "(" of an
	// if/for/while/with header (a "/" after its ")" starts a regex)
	var ctx []byte
	pop := func() byte {
		if len(ctx) == 0 {
			return 0
		}
		t := ctx[len(ctx)-1]
		ctx = ctx[:len(ctx)-1]
		return t
	}

	scanTmpl := func() {
		seg := i
		for i < len(s) {
			switch s[i] {
			case '\\':
				l.add(seg, i, String)
				i = escEnd(s, i)
				seg = i
			case '`':
				i++
				l.add(seg, i, String)
				mode = jsNormal
				prev = 'o'
				return
			case '$':
				if i+1 < len(s) && s[i+1] == '{' {
					l.add(seg, i, String)
					l.add(i, i+2, Punct)
					i += 2
					stk = stk.push(true)
					ctx = append(ctx, '{')
					mode = jsNormal
					prev = 'n'
					return
				}
				i++
			default:
				i++
			}
		}
		l.add(seg, len(s), String)
		mode = jsTmpl
	}

	switch mode {
	case jsBlock:
		k := indexFrom(s, 0, "*/")
		if k < 0 {
			l.add(0, len(s), Comment)
			return l.out, st
		}
		l.add(0, k+2, Comment)
		i = k + 2
		mode = jsNormal
	case jsTmpl:
		scanTmpl()
	}
	if mode == jsNormal && i == 0 && len(s) > 1 && s[0] == '#' && s[1] == '!' {
		l.add(0, len(s), Comment)
		return l.out, State(stk) << 2
	}

	for i < len(s) {
		if mode == jsTmpl { // a template resumed after "}" or started below
			scanTmpl()
			continue
		}
		c := s[i]
		switch {
		case isSpace(c):
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			l.add(i, len(s), Comment)
			return l.out, State(stk)<<2 | jsNormal
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			k := indexFrom(s, i+2, "*/")
			if k < 0 {
				l.add(i, len(s), Comment)
				return l.out, State(stk)<<2 | jsBlock
			}
			l.add(i, k+2, Comment)
			i = k + 2
		case c == '`':
			l.add(i, i+1, String)
			i++
			mode = jsTmpl
		case c == '"' || c == '\'':
			i, _ = l.quoted(i, c, true, false, true, String)
			prev = 'o'
		case isDigit(c) || (c == '.' && i+1 < len(s) && isDigit(s[i+1]) && prev != 'o'):
			e := numEnd(s, i)
			l.add(i, e, Number)
			i, prev = e, 'o'
		case c == '#' && i+1 < len(s) && isIdentStart(s[i+1]):
			e := identEnd(s, i+1, true)
			l.add(i, e, Property)
			i, prev = e, 'o'
		case isIdentStart(c) || c == '$':
			e := identEnd(s, i, true)
			w := s[i:e]
			var top byte
			if len(ctx) > 0 {
				top = ctx[len(ctx)-1]
			}
			k, np := j.word(s, i, e, w, prev, prevWord, top)
			l.add(i, e, k)
			i, prev, prevWord = e, np, w
			if prev == 'd' {
				prevWord = ""
			}
		case c == '<' && j.JSX && prev != 'o' && i+1 < len(s) && (isLetter(s[i+1]) || s[i+1] == '>' || s[i+1] == '/' || s[i+1] == '_' || s[i+1] == '$'):
			i, prev = j.jsxTag(&l, i, &stk, &mode)
			prevWord = ""
		case c == '/':
			if prev != 'o' {
				if e := regexEnd(s, i); e > 0 {
					l.add(i, e, String)
					i, prev = e, 'o'
					continue
				}
			}
			l.add(i, i+1, Punct)
			i, prev = i+1, 'n'
			prevWord = ""
		case c == '(' || c == '[':
			l.add(i, i+1, Punct)
			if c == '(' && (prevWord == "if" || prevWord == "for" || prevWord == "while" || prevWord == "with") {
				ctx = append(ctx, 'k')
			} else {
				ctx = append(ctx, c)
			}
			i, prev, prevWord = i+1, 'n', ""
		case c == '{':
			l.add(i, i+1, Punct)
			stk = stk.push(false)
			ctx = append(ctx, '{')
			i, prev, prevWord = i+1, 'n', ""
		case c == '}':
			if stk.top() {
				stk = stk.pop()
				pop()
				l.add(i, i+1, Punct)
				i++
				mode = jsTmpl
				continue
			}
			stk = stk.pop()
			pop()
			l.add(i, i+1, Punct)
			i, prev, prevWord = i+1, 'n', ""
		case c == ')' || c == ']':
			l.add(i, i+1, Punct)
			prev = 'o'
			if pop() == 'k' {
				prev = 'n'
			}
			i, prevWord = i+1, ""
		case c == '.':
			if strings3(s, i) {
				l.add(i, i+3, Punct)
				i, prev = i+3, 'n'
			} else {
				l.add(i, i+1, Punct)
				i, prev = i+1, 'd'
			}
			prevWord = ""
		case c == '?' && i+2 < len(s) && s[i+1] == '.' && !isDigit(s[i+2]):
			l.add(i, i+2, Punct)
			i, prev, prevWord = i+2, 'd', ""
		case c == '@' && j.TS:
			i, prev = i+1, 'n'
		default:
			l.add(i, i+1, Punct)
			i, prev, prevWord = i+1, 'n', ""
		}
	}
	return l.out, State(stk)<<2 | State(mode)
}

func strings3(s string, i int) bool {
	return i+2 < len(s) && s[i+1] == '.' && s[i+2] == '.'
}

// word classifies an identifier; it returns its kind and the new prev.
func (j JS) word(s string, i, e int, w string, prev byte, prevWord string, top byte) (Kind, byte) {
	if prev == 'd' {
		if n := skipSpaces(s, e); n < len(s) && s[n] == '(' {
			return Function, 'o'
		}
		return Property, 'o'
	}
	switch prevWord {
	case "let", "const", "var", "using":
		if !jsKeywords[w] {
			return Definition, 'o'
		}
	case "function":
		if !jsKeywords[w] {
			return Function, 'o'
		}
	case "class":
		if !jsKeywords[w] {
			return Type, 'o'
		}
	case "new":
		if !jsKeywords[w] {
			return Type, 'o'
		}
	case "interface", "type", "enum", "namespace", "module":
		if j.TS && !jsKeywords[w] && !tsKeywords[w] {
			return Type, 'o'
		}
	}
	if jsAtoms[w] {
		return Number, 'o'
	}
	if w == "this" {
		return Keyword, 'o'
	}
	if jsKeywords[w] || (j.TS && tsKeywords[w] && tsKeywordHere(s, e, w)) {
		return Keyword, 'n'
	}
	if j.TS {
		if tsTypes[w] {
			return Type, 'o'
		}
		if isUpper(w[0]) && (prevIsTypeCtx(s, i) || prevWord == "extends" || prevWord == "implements" || prevWord == "as" || prevWord == "is" || prevWord == "keyof" || prevWord == "satisfies") {
			return Type, 'o'
		}
	}
	n := skipSpaces(s, e)
	if n < len(s) {
		if s[n] == '(' {
			return Function, 'o'
		}
		colon := s[n] == ':' && (n+1 >= len(s) || s[n+1] != ':')
		if j.TS && s[n] == '?' && n+1 < len(s) && s[n+1] == ':' { // optional parameter
			colon = true
		}
		if colon && prevIsKeyCtx(s, i) {
			switch {
			case top == '{':
				return Property, 'o' // object literal key: { a: 1, b: 2 }
			case top == 0 && prevByte(s, i) == 0:
				return Definition, 'o' // label
			case top == '(' && j.TS:
				return Definition, 'o' // typed parameter
			}
		}
	}
	return Plain, 'o'
}

// tsKeywordHere keeps TypeScript's contextual keywords (type, is, module…)
// as identifiers when they are used as one: followed by "(", ".", "=", ":"
// or ",".
func tsKeywordHere(s string, e int, w string) bool {
	n := skipSpaces(s, e)
	if n >= len(s) {
		return w != "type" && w != "module" && w != "namespace" && w != "global"
	}
	switch s[n] {
	case '(', '.', '=', ':', ',', ')', ';', '[':
		return false
	}
	return true
}

// prevByte returns the last non-space byte before i (0 at line start).
func prevByte(s string, i int) byte {
	for i--; i >= 0; i-- {
		if !isSpace(s[i]) {
			return s[i]
		}
	}
	return 0
}

func prevIsTypeCtx(s string, i int) bool {
	switch prevByte(s, i) {
	case ':', '<', '|', '&':
		return true
	}
	return false
}

func prevIsKeyCtx(s string, i int) bool {
	switch prevByte(s, i) {
	case 0, '{', ',', '(':
		return true
	}
	return false
}

// regexEnd returns the end of the regular expression literal starting at
// s[i] == '/', 0 if the line has no closing "/".
func regexEnd(s string, i int) int {
	inClass := false
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '/':
			if !inClass {
				if j == i+1 {
					return 0
				}
				j++
				for j < len(s) && isLetter(s[j]) {
					j++
				}
				return j
			}
		}
	}
	return 0
}

// jsxTag highlights one JSX tag starting at s[i] == '<' on this line: the
// brackets are Punct, attribute names Property, quoted values String, and
// the tag name plain. An attribute "{" hands over to JS. Text between tags
// on the same line stays plain.
func (j JS) jsxTag(l *lexer, i int, stk *stackState, mode *int) (int, byte) {
	s := l.s
	start := i
	i++
	closing := false
	if i < len(s) && s[i] == '/' {
		closing = true
		i++
	}
	l.add(start, i, Punct)
	for i < len(s) && (isIdent(s[i]) || s[i] == '.' || s[i] == '-' || s[i] == ':' || s[i] == '$') {
		i++
	}
	for i < len(s) {
		c := s[i]
		switch {
		case isSpace(c):
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '>':
			l.add(i, i+2, Punct)
			return i + 2, 'o'
		case c == '>':
			l.add(i, i+1, Punct)
			i++
			if !closing {
				// children text up to the next "<" or "{" is plain
				for i < len(s) && s[i] != '<' && s[i] != '{' {
					i++
				}
			}
			return i, 'n'
		case c == '"' || c == '\'':
			i, _ = l.quoted(i, c, false, false, false, String)
		case c == '=':
			l.add(i, i+1, Punct)
			i++
		case c == '{':
			l.add(i, i+1, Punct)
			*stk = stk.push(false)
			return i + 1, 'n'
		case isIdentStart(c):
			e := i
			for e < len(s) && (isIdent(s[e]) || s[e] == '-' || s[e] == ':') {
				e++
			}
			l.add(i, e, Property)
			i = e
		default:
			return i, 'n'
		}
	}
	return i, 'n'
}
