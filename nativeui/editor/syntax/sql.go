package syntax

// SQL tokenizes SQL with the PostgreSQL dialect of @codemirror/lang-sql:
// keywords Keyword, type names Type, true/false/null Number, strings and
// "quoted identifiers" String (both continue across lines), $$ dollar
// quoted bodies String, "--" and "/* */" comments, numbers, and
// operators/punctuation Punct. The keyword and type lists are the dialect's
// own (sqlwords.go, generated); matching is case-insensitive.
type SQL struct{}

// NewSQL returns an incremental highlighter for SQL source.
func NewSQL() *Incremental { return NewIncremental(SQL{}) }

const (
	sqlNormal  = 0
	sqlComment = 1
	sqlString  = 2
	sqlQuoted  = 3
	sqlDollar  = 4
)

var (
	sqlKeywords = wordSet(sqlKeywordList)
	sqlTypes    = wordSet(sqlTypeList)
)

const sqlOperators = "+-*/<>=~!@#%^&|`?"

// TokenizeLine implements Tokenizer.
func (SQL) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	i := 0
	switch st {
	case sqlComment:
		k := indexFrom(s, 0, "*/")
		if k < 0 {
			l.add(0, len(s), Comment)
			return l.out, st
		}
		l.add(0, k+2, Comment)
		i = k + 2
	case sqlString, sqlQuoted:
		q := byte('\'')
		if st == sqlQuoted {
			q = '"'
		}
		e, ok := sqlQuote(&l, 0, q, true)
		if !ok {
			return l.out, st
		}
		i = e
	case sqlDollar:
		k := indexFrom(s, 0, "$$")
		if k < 0 {
			l.add(0, len(s), String)
			return l.out, st
		}
		l.add(0, k+2, String)
		i = k + 2
	}
	for i < len(s) {
		c := s[i]
		switch {
		case isSpace(c):
			i++
		case c == '-' && i+1 < len(s) && s[i+1] == '-':
			l.add(i, len(s), Comment)
			return l.out, sqlNormal
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			k := indexFrom(s, i+2, "*/")
			if k < 0 {
				l.add(i, len(s), Comment)
				return l.out, sqlComment
			}
			l.add(i, k+2, Comment)
			i = k + 2
		case c == '\'' || c == '"':
			e, ok := sqlQuote(&l, i, c, false)
			if !ok {
				if c == '"' {
					return l.out, sqlQuoted
				}
				return l.out, sqlString
			}
			i = e
		case c == '$' && i+1 < len(s) && s[i+1] == '$':
			k := indexFrom(s, i+2, "$$")
			if k < 0 {
				l.add(i, len(s), String)
				return l.out, sqlDollar
			}
			l.add(i, k+2, String)
			i = k + 2
		case isDigit(c) || (c == '.' && i+1 < len(s) && isDigit(s[i+1])):
			e := i
			for e < len(s) && isDigit(s[e]) {
				e++
			}
			if e < len(s) && s[e] == '.' {
				e++
				for e < len(s) && isDigit(s[e]) {
					e++
				}
			}
			if e < len(s) && (s[e] == 'e' || s[e] == 'E') {
				k := e + 1
				if k < len(s) && (s[k] == '+' || s[k] == '-') {
					k++
				}
				if k < len(s) && isDigit(s[k]) {
					for k < len(s) && isDigit(s[k]) {
						k++
					}
					e = k
				}
			}
			l.add(i, e, Number)
			i = e
		case isIdentStart(c):
			e := identEnd(s, i, false)
			// E'…', B'…', X'…' and U&'…' style prefixes
			if e == i+1 && e < len(s) && s[e] == '\'' && (c|0x20 == 'e' || c|0x20 == 'b' || c|0x20 == 'x' || c|0x20 == 'n') {
				l.add(i, e, String)
				e2, ok := sqlQuote(&l, e, '\'', false)
				if !ok {
					return l.out, sqlString
				}
				i = e2
				break
			}
			w := lowerASCII(s[i:e])
			switch {
			case w == "true" || w == "false" || w == "null" || w == "unknown":
				l.add(i, e, Number)
			case sqlKeywords[w]:
				l.add(i, e, Keyword)
			case sqlTypes[w]:
				l.add(i, e, Type)
			}
			i = e
		case c == '(' || c == ')' || c == '[' || c == ']' || c == '{' || c == '}' || c == ';' || c == ',' || c == '.' || c == ':':
			l.add(i, i+1, Punct)
			i++
		case indexByteFrom(sqlOperators, 0, c) >= 0:
			l.add(i, i+1, Punct)
			i++
		default:
			i++
		}
	}
	return l.out, sqlNormal
}

// sqlQuote lexes a quoted run from i (the opening quote, or a continuation
// line start when cont); a doubled quote is an escape, backslashes are not
// (PostgreSQL's default).
func sqlQuote(l *lexer, i int, q byte, cont bool) (int, bool) {
	s := l.s
	j := i
	if !cont {
		j++
	}
	for j < len(s) {
		if s[j] == q {
			if j+1 < len(s) && s[j+1] == q {
				j += 2
				continue
			}
			l.add(i, j+1, String)
			return j + 1, true
		}
		j++
	}
	l.add(i, len(s), String)
	return len(s), false
}
