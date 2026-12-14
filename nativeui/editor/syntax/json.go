package syntax

// JSON tokenizes JSON like @codemirror/lang-json in Flint's theme: object
// keys Property, string values String, numbers Number, true/false/null
// Number (the theme's bool/null colour), and "{ } [ ] , :" Punct. Lines are
// independent (JSON strings can't span lines), so there is no state.
type JSON struct{}

// NewJSON returns an incremental highlighter for JSON.
func NewJSON() *Incremental { return NewIncremental(JSON{}) }

// TokenizeLine implements Tokenizer.
func (JSON) TokenizeLine(s string, _ State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case isSpace(c):
			i++
		case c == '"':
			e, _ := l.quoted(i, '"', true, false, false, String)
			if n := skipSpaces(s, e); n < len(s) && s[n] == ':' && len(l.out) > 0 {
				l.out[len(l.out)-1].Kind = Property
			}
			i = e
		case isDigit(c) || (c == '-' && i+1 < len(s) && isDigit(s[i+1])):
			e := i + 1
			for e < len(s) && (isDigit(s[e]) || s[e] == '.' || s[e] == 'e' || s[e] == 'E' || ((s[e] == '+' || s[e] == '-') && (s[e-1] == 'e' || s[e-1] == 'E'))) {
				e++
			}
			l.add(i, e, Number)
			i = e
		case isLetter(c):
			e := i
			for e < len(s) && isLetter(s[e]) {
				e++
			}
			switch s[i:e] {
			case "true", "false", "null":
				l.add(i, e, Number)
			}
			i = e
		case c == '{' || c == '}' || c == '[' || c == ']' || c == ',' || c == ':':
			l.add(i, i+1, Punct)
			i++
		default:
			i++
		}
	}
	return l.out, 0
}
