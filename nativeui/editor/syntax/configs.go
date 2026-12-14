package syntax

import "regexp"

// ---- go.mod / go.work / go.sum -------------------------------------------

// GoMod tokenizes go.mod, go.work and go.sum like Flint's own grammar in
// frontend/src/lib/gomod.ts: directives at column 0 are Keyword, "//"
// comments Comment, quoted strings and go.sum hashes String, versions
// Number, "(", ")" and "=>" Punct; module paths are Plain. State 1 is
// inside a "( … )" block.
type GoMod struct{}

// NewGoMod returns an incremental highlighter for go.mod files.
func NewGoMod() *Incremental { return NewIncremental(GoMod{}) }

var goModDirectives = wordSet("module go toolchain require replace exclude retract use godebug tool ignore")

// TokenizeLine implements Tokenizer.
func (GoMod) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	inBlock := st == 1
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case isSpace(c):
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			l.add(i, len(s), Comment)
			i = len(s)
		case c == '(':
			l.add(i, i+1, Punct)
			inBlock = true
			i++
		case c == ')':
			l.add(i, i+1, Punct)
			inBlock = false
			i++
		case c == '=' && i+1 < len(s) && s[i+1] == '>':
			l.add(i, i+2, Punct)
			i += 2
		case c == '"':
			i, _ = l.quoted(i, '"', true, false, false, String)
		case c == '`':
			e := indexByteFrom(s, i+1, '`')
			if e < 0 {
				e = len(s) - 1
			}
			l.add(i, e+1, String)
			i = e + 1
		default:
			if e := goModVersion(s, i); e > 0 {
				l.add(i, e, Number)
				i = e
				break
			}
			if len(s) >= i+3 && s[i:i+3] == "h1:" {
				e := i + 3
				for e < len(s) && (isLetter(s[e]) || isDigit(s[e]) || s[e] == '+' || s[e] == '/' || s[e] == '=') {
					e++
				}
				if e > i+3 {
					l.add(i, e, String)
					i = e
					break
				}
			}
			e := i
			for e < len(s) && !isSpace(s[e]) && s[e] != '(' && s[e] != ')' && s[e] != '"' {
				e++
			}
			if e == i {
				e++
			}
			if i == 0 && goModDirectives[s[i:e]] {
				l.add(i, e, Keyword)
			}
			i = e
		}
	}
	if inBlock {
		return l.out, 1
	}
	return l.out, 0
}

// goModVersion matches v1.2.3[-+.\w]* or 1.22[.3] at s[i]; the end or 0.
func goModVersion(s string, i int) int {
	j := i
	if j < len(s) && s[j] == 'v' {
		j++
		j2, n := digitsDot(s, j)
		if n >= 3 {
			j = j2
			for j < len(s) && (isIdent(s[j]) || s[j] == '.' || s[j] == '+' || s[j] == '-') {
				j++
			}
			return j
		}
		return 0
	}
	j2, n := digitsDot(s, j)
	if n >= 2 && (j2 >= len(s) || !isIdent(s[j2])) {
		return j2
	}
	return 0
}

// digitsDot reads digits separated by single dots; n is the number of groups.
func digitsDot(s string, i int) (int, int) {
	n := 0
	for {
		k := i
		for k < len(s) && isDigit(s[k]) {
			k++
		}
		if k == i {
			return i, n
		}
		n++
		i = k
		if i+1 < len(s) && s[i] == '.' && isDigit(s[i+1]) && n < 3 {
			i++
			continue
		}
		return i, n
	}
}

// ---- TOML ----------------------------------------------------------------

// TOML tokenizes TOML like CodeMirror's legacy "toml" mode: keys (and
// strings on the left of "=") are Property, [tables], dates and
// true/false are Number (the mode calls them atoms), numbers Number,
// string values String (multi-line """ and ”' strings continue), "#"
// comments, and array brackets Punct.
type TOML struct{}

// NewTOML returns an incremental highlighter for TOML source.
func NewTOML() *Incremental { return NewIncremental(TOML{}) }

// State: bits 0-1 the open multi-line string (0 none, 1 """, 2 ”'); bit 2
// whether the key side ("lhs") was active when it opened; bits 3.. the array
// depth. Array depth also keeps lhs false at line starts.
func tomlState(str int, lhs bool, arr int) State {
	st := State(str) | State(min(arr, 1<<20))<<3
	if lhs && str != 0 {
		st |= 4
	}
	return st
}

var tomlDate = regexp.MustCompile(`^\d\d\d\d[\d\-:.T]*Z`)

// TokenizeLine implements Tokenizer.
func (TOML) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	str := int(st & 3)
	lhs := st&4 != 0
	arr := int(st >> 3)
	i := 0
	if str == 0 {
		lhs = arr == 0
	}
	strKind := func(lhs bool) Kind {
		if lhs {
			return Property
		}
		return String
	}
	for i < len(s) || str != 0 {
		if str != 0 {
			delim := `"""`
			if str == 2 {
				delim = `'''`
			}
			start := i
			closed := false
			for i < len(s) {
				if len(s)-i >= 3 && s[i:i+3] == delim {
					i += 3
					closed = true
					break
				}
				if s[i] == '\\' {
					i++
				}
				i++
			}
			i = min(i, len(s))
			l.add(start, i, strKind(lhs))
			if !closed {
				return l.out, tomlState(str, lhs, arr)
			}
			str = 0
			continue
		}
		c := s[i]
		switch {
		case c == '"' || c == '\'':
			delim := string(c)
			if len(s)-i >= 3 && s[i:i+3] == delim+delim+delim {
				delim = delim + delim + delim
			}
			if len(delim) == 3 {
				if c == '"' {
					str = 1
				} else {
					str = 2
				}
				l.add(i, i+3, strKind(lhs))
				i += 3
				continue
			}
			j := i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' && c == '"' {
					j++
				}
				j++
			}
			j = min(j+1, len(s))
			l.add(i, j, strKind(lhs))
			i = j
		case arr > 0 && c == ']':
			l.add(i, i+1, Punct)
			arr--
			i++
		case lhs && c == '[':
			e := indexByteFrom(s, i, ']')
			if e < 0 {
				e = len(s) - 1
			}
			e++
			if e < len(s) && s[e] == ']' {
				e++
			}
			l.add(i, e, Number)
			i = e
		case c == '#':
			l.add(i, len(s), Comment)
			i = len(s)
		case isSpace(c):
			i++
		case lhs && c != '=':
			e := i
			for e < len(s) && s[e] != '=' && s[e] != ' ' {
				e++
			}
			l.add(i, e, Property)
			i = e
		case lhs: // c == '='
			lhs = false
			i++
		case !lhs && c >= '0' && c <= '9' && tomlDate.MatchString(s[i:]):
			e := i + len(tomlDate.FindString(s[i:]))
			l.add(i, e, Number)
			i = e
		case !lhs && (hasPrefix(s, i, "true") || hasPrefix(s, i, "false")):
			e := i + 4
			if s[i] == 'f' {
				e++
			}
			l.add(i, e, Number)
			i = e
		case !lhs && c == '[':
			l.add(i, i+1, Punct)
			arr++
			i++
		case !lhs && (isDigit(c) || (c == '-' && i+1 < len(s) && isDigit(s[i+1]))):
			e := i
			if c == '-' {
				e++
			}
			for e < len(s) && isDigit(s[e]) {
				e++
			}
			if e+1 < len(s) && s[e] == '.' && isDigit(s[e+1]) {
				e++
				for e < len(s) && isDigit(s[e]) {
					e++
				}
			}
			l.add(i, e, Number)
			i = e
		default:
			i++
		}
	}
	return l.out, tomlState(0, lhs, arr)
}

func hasPrefix(s string, i int, p string) bool { return len(s)-i >= len(p) && s[i:i+len(p)] == p }

// ---- .properties, .ini, .env, .editorconfig -------------------------------

// Properties tokenizes key/value files like CodeMirror's legacy
// "properties" mode (used for .env, .ini, .editorconfig, .npmrc): "#", "!"
// and ";" comment lines, [sections] as Keyword, keys as Definition, values
// Plain. A value ending in a backslash continues on the next line.
type Properties struct{}

// NewProperties returns an incremental highlighter for properties files.
func NewProperties() *Incremental { return NewIncremental(Properties{}) }

// TokenizeLine implements Tokenizer.
func (Properties) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	if st == 1 { // continued value
		return l.out, contState(s)
	}
	i := skipSpaces(s, 0)
	if i >= len(s) {
		return l.out, 0
	}
	switch s[i] {
	case '#', '!', ';':
		l.add(i, len(s), Comment)
		return l.out, 0
	case '[':
		e := indexByteFrom(s, i, ']')
		if e < 0 {
			e = len(s) - 1
		}
		l.add(i, e+1, Keyword)
		return l.out, 0
	}
	e := i
	for e < len(s) && s[e] != '=' && s[e] != ':' {
		e++
	}
	l.add(i, e, Definition)
	if e >= len(s) {
		return l.out, 0
	}
	return l.out, contState(s)
}

// contState is 1 when the line ends in an odd run of backslashes.
func contState(s string) State {
	n := 0
	for i := len(s) - 1; i >= 0 && s[i] == '\\'; i-- {
		n++
	}
	return State(n & 1)
}

// ---- Dockerfile ------------------------------------------------------------

// Dockerfile tokenizes Dockerfiles like CodeMirror's legacy "dockerfile"
// mode: instructions (FROM, RUN, COPY, …, case-insensitive) at the start of
// a line are Keyword, "AS" after FROM is Keyword, comment lines are Comment,
// quoted strings are String and numbers after EXPOSE are Number. State 1 is
// a line continued with a trailing backslash.
type Dockerfile struct{}

// NewDockerfile returns an incremental highlighter for Dockerfiles.
func NewDockerfile() *Incremental { return NewIncremental(Dockerfile{}) }

var dockerInstructions = wordSet(`from expose run cmd entrypoint shell arg maintainer label env add copy volume user workdir
onbuild stopsignal healthcheck`)

// TokenizeLine implements Tokenizer.
func (Dockerfile) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	i := skipSpaces(s, 0)
	if i < len(s) && s[i] == '#' {
		l.add(i, len(s), Comment)
		return l.out, st
	}
	instr := ""
	if st == 0 && i < len(s) && isLetter(s[i]) {
		e := identEnd(s, i, false)
		if w := lowerASCII(s[i:e]); dockerInstructions[w] && (e >= len(s) || isSpace(s[e])) {
			l.add(i, e, Keyword)
			instr = w
			i = e
		}
	}
	for i < len(s) {
		c := s[i]
		switch {
		case c == '"' || c == '\'':
			i, _ = l.quoted(i, c, true, false, false, String)
		case instr == "expose" && isDigit(c):
			e := i
			for e < len(s) && isDigit(s[e]) {
				e++
			}
			l.add(i, e, Number)
			i = e
		case isLetter(c):
			e := identEnd(s, i, false)
			if instr == "from" && hasPrefixFold(s, i, "as") && e == i+2 {
				l.add(i, e, Keyword)
			}
			i = e
		default:
			i++
		}
	}
	if n := len(s); n > 0 && s[n-1] == '\\' {
		return l.out, 1
	}
	return l.out, 0
}
