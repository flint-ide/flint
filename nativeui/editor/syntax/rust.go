package syntax

// Rust tokenizes Rust like CodeMirror's legacy "rust" mode, whose token
// classes the web theme colours as: keywords Keyword (the names after
// let/fn/struct/enum/mod/type/union are Definition), char and byte literals
// and strings String (raw strings and block comments continue across
// lines), numbers Number, the primitive type names and Self Number (the
// mode calls them atoms), line and block comments Comment, and the
// operators "-+/*=<>!" Punct. true/false/Some/None/Ok/Err, macro names,
// attributes and other punctuation are Plain, as in the web editor.
type Rust struct{}

// NewRust returns an incremental highlighter for Rust source.
func NewRust() *Incremental { return NewIncremental(Rust{}) }

const (
	rsNormal  = 0
	rsComment = 1
	rsString  = 2
	rsRaw     = 3
	rsRawHash = 4
)

var rsKeywords = wordSet(`abstract alignof as async await box break continue const crate do dyn else enum extern fn for
final if impl in loop macro match mod move offsetof override priv proc pub pure ref return self sizeof static struct
super trait type typeof union unsafe unsized use virtual where while yield`)

var rsAtoms = wordSet("Self isize usize char bool u8 u16 u32 u64 f16 f32 f64 i8 i16 i32 i64 str Option")

var rsDefiners = wordSet("fn enum mod struct type union")

// TokenizeLine implements Tokenizer.
func (Rust) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	i := 0
	switch st {
	case rsComment:
		k := indexFrom(s, 0, "*/")
		if k < 0 {
			l.add(0, len(s), Comment)
			return l.out, st
		}
		l.add(0, k+2, Comment)
		i = k + 2
	case rsString:
		e, ok := rsStr(&l, 0, false)
		if !ok {
			return l.out, st
		}
		i = e
	case rsRaw, rsRawHash:
		e, ok := rsRawStr(&l, 0, st == rsRawHash)
		if !ok {
			return l.out, st
		}
		i = e
	}
	for i < len(s) {
		c := s[i]
		switch {
		case isSpace(c):
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			l.add(i, len(s), Comment)
			return l.out, rsNormal
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			k := indexFrom(s, i+2, "*/")
			if k < 0 {
				l.add(i, len(s), Comment)
				return l.out, rsComment
			}
			l.add(i, k+2, Comment)
			i = k + 2
		case c == '"':
			l.add(i, i+1, String)
			e, ok := rsStr(&l, i+1, false)
			if !ok {
				return l.out, rsString
			}
			i = e
		case (c == 'b' || c == 'r') && rsRawStart(s, i) > 0:
			q := rsRawStart(s, i)
			hash := q > 0 && s[q-1] == '#'
			l.add(i, q+1, String)
			e, ok := rsRawStr(&l, q+1, hash)
			if !ok {
				if hash {
					return l.out, rsRawHash
				}
				return l.out, rsRaw
			}
			i = e
		case c == 'b' && i+1 < len(s) && s[i+1] == '"':
			l.add(i, i+2, String)
			e, ok := rsStr(&l, i+2, false)
			if !ok {
				return l.out, rsString
			}
			i = e
		case c == '\'' || (c == 'b' && i+1 < len(s) && s[i+1] == '\''):
			if e := rsChar(s, i); e > 0 {
				l.add(i, e, String)
				i = e
			} else {
				i++
			}
		case isDigit(c):
			e := numEnd(s, i)
			l.add(i, e, Number)
			i = e
		case isIdentStart(c):
			e := identEnd(s, i, false)
			w := s[i:e]
			switch {
			case rsDefiners[w] || w == "let":
				l.add(i, e, Keyword)
				i = e
				j := skipSpaces(s, e)
				if w == "let" && j+3 <= len(s) && s[j:j+3] == "mut" && j+3 < len(s) && isSpace(s[j+3]) {
					l.add(j, j+3, Keyword)
					j = skipSpaces(s, j+3)
				}
				if j > e && j < len(s) && isIdentStart(s[j]) {
					e2 := identEnd(s, j, false)
					l.add(j, e2, Definition)
					i = e2
				}
				continue
			case rsKeywords[w]:
				l.add(i, e, Keyword)
			case rsAtoms[w]:
				l.add(i, e, Number)
			}
			i = e
			if i < len(s) && s[i] == '!' { // macro name
				i++
			}
		case c == '-' || c == '+' || c == '/' || c == '*' || c == '=' || c == '<' || c == '>' || c == '!':
			l.add(i, i+1, Punct)
			i++
		default:
			i++
		}
	}
	return l.out, rsNormal
}

// rsRawStart returns the index of the opening quote of a raw string
// (r"…", br"…", r#"…"#) starting at s[i], or 0.
func rsRawStart(s string, i int) int {
	j := i
	if s[j] == 'b' {
		j++
	}
	if j >= len(s) || s[j] != 'r' {
		return 0
	}
	j++
	for j < len(s) && s[j] == '#' {
		j++
	}
	if j < len(s) && s[j] == '"' {
		return j
	}
	return 0
}

// rsStr lexes the rest of a string from i; escapes are part of the String.
func rsStr(l *lexer, i int, _ bool) (int, bool) {
	s := l.s
	j := i
	for j < len(s) {
		switch s[j] {
		case '\\':
			j += 2
			continue
		case '"':
			l.add(i, j+1, String)
			return j + 1, true
		}
		j++
	}
	l.add(i, len(s), String)
	return len(s), false
}

func rsRawStr(l *lexer, i int, hash bool) (int, bool) {
	s := l.s
	for j := i; j < len(s); j++ {
		if s[j] != '"' {
			continue
		}
		if !hash {
			l.add(i, j+1, String)
			return j + 1, true
		}
		k := j + 1
		for k < len(s) && s[k] == '#' {
			k++
		}
		if k > j+1 {
			l.add(i, k, String)
			return k, true
		}
	}
	l.add(i, len(s), String)
	return len(s), false
}

// rsChar returns the end of a char/byte literal at s[i] ('x', '\n', b'x',
// '\u{1F600}'), or 0 when it is a lifetime or unterminated.
func rsChar(s string, i int) int {
	j := i
	if s[j] == 'b' {
		j++
	}
	j++ // opening quote
	if j >= len(s) {
		return 0
	}
	if s[j] == '\\' {
		j++
		if j < len(s) && s[j] == 'u' && j+1 < len(s) && s[j+1] == '{' {
			k := indexByteFrom(s, j, '}')
			if k < 0 {
				return 0
			}
			j = k
		} else if j < len(s) && s[j] == 'x' {
			j += 2
		}
		j++
	} else if s[j] == '\'' {
		return 0
	} else {
		// one UTF-8 character
		j++
		for j < len(s) && s[j]&0xC0 == 0x80 {
			j++
		}
	}
	if j < len(s) && s[j] == '\'' {
		return j + 1
	}
	return 0
}
