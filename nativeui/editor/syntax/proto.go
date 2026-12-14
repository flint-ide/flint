package syntax

// Proto tokenizes Protocol Buffers like CodeMirror's legacy "protobuf" mode:
// keywords (matched case-insensitively, as the mode does), numbers, strings
// and // comments. The mode has no block comments or other states, and
// neither has this tokenizer.
type Proto struct{}

// NewProto returns an incremental highlighter for .proto source.
func NewProto() *Incremental { return NewIncremental(Proto{}) }

var protoKeywords = wordSet(`package message import syntax required optional repeated reserved default extensions packed
bool bytes double enum float string int32 int64 uint32 uint64 sint32 sint64 fixed32 fixed64 sfixed32 sfixed64
option service rpc returns`)

// TokenizeLine implements Tokenizer.
func (Proto) TokenizeLine(s string, _ State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case isSpace(c):
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			l.add(i, len(s), Comment)
			return l.out, 0
		case isDigit(c) || ((c == '+' || c == '-' || c == '.') && i+1 < len(s) && (isDigit(s[i+1]) || (s[i+1] == '.' && i+2 < len(s) && isDigit(s[i+2])))):
			e := i
			if c == '+' || c == '-' {
				e++
			}
			e = numEnd(s, e)
			l.add(i, e, Number)
			i = e
		case c == '"' || c == '\'':
			// the mode's regexps: a quote, anything but the quote, the quote
			e := indexByteFrom(s, i+1, c)
			if e < 0 {
				i++ // unterminated: not a string, the mode skips the quote
				break
			}
			l.add(i, e+1, String)
			i = e + 1
		case isIdentStart(c):
			e := identEnd(s, i, false)
			if protoKeywords[lowerASCII(s[i:e])] {
				l.add(i, e, Keyword)
			}
			i = e
		default:
			i++
		}
	}
	return l.out, 0
}
