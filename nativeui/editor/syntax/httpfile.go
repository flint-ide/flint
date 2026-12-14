package syntax

import "regexp"

// HTTP tokenizes .http / .rest request files like Flint's own mode in
// frontend/src/lib/httpLanguage.ts (IntelliJ HTTP Client format): "###"
// separators are Keyword, "# @name" directives Keyword, comments Comment,
// "@var = value" definitions Definition with String values, the request
// method Keyword, "HTTP/1.1" Type, {{variables}} Number (the web theme's
// atom colour), header names Property, and JSON body strings, numbers and
// true/false/null.
type HTTP struct{}

// NewHTTP returns an incremental highlighter for .http / .rest files.
func NewHTTP() *Incremental { return NewIncremental(HTTP{}) }

// State: phase in bits 0-1 (before, request, headers, body), the number of
// body lines seen (capped at 2) in bits 2-3.
const (
	httpBefore = iota
	httpRequest
	httpHeaders
	httpBody
)

var httpMethods = wordSet("GET POST PUT PATCH DELETE HEAD OPTIONS TRACE CONNECT")

var (
	httpDirective = regexp.MustCompile(`^(#+|//)\s*(@)`)
	httpVersion   = regexp.MustCompile(`^HTTP/\d(\.\d)?\s*$`)
	httpHdrName   = regexp.MustCompile(`^[^:\s]+\s*:`)
	httpNum       = regexp.MustCompile(`^-?\d+(\.\d+)?([eE][+-]?\d+)?\b`)
	httpLit       = regexp.MustCompile(`^(true|false|null)\b`)
	httpDefName   = regexp.MustCompile(`^@[A-Za-z_][\w.-]*`)
	httpAtWord    = regexp.MustCompile(`^@[\w-]+`)
)

// the part of a line being read
const (
	partStart = iota
	partValue
	partPath
	partURL
)

// TokenizeLine implements Tokenizer.
func (HTTP) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	phase := int(st & 3)
	bodyLines := int(st >> 2 & 3)
	pack := func() State { return State(phase) | State(bodyLines)<<2 }
	if s == "" { // CodeMirror's blankLine
		if phase == httpRequest || phase == httpHeaders {
			phase = httpBody
		}
		return l.out, pack()
	}
	part := partStart
	if len(s) >= 3 && s[:3] == "###" {
		l.add(0, len(s), Keyword)
		return l.out, httpBefore
	}
	if phase == httpRequest {
		phase = httpHeaders
	}
	if phase == httpBody && bodyLines < 3 {
		bodyLines++
	}
	i := 0
	first := true
	for i < len(s) {
		sol := first
		first = false
		switch phase {
		case httpBefore:
			i = httpBeforeTok(&l, i, &part, &phase)
		case httpRequest:
			i = httpRequestTok(&l, i)
		case httpHeaders:
			i = httpHeaderTok(&l, i, &part, sol)
		default:
			i = httpBodyTok(&l, i, &part, sol, bodyLines)
		}
	}
	return l.out, pack()
}

// httpVarEnd returns the end of the {{variable}} at s[i], or -1.
func httpVarEnd(s string, i int) int {
	if !hasPrefix(s, i, "{{") {
		return -1
	}
	for j := i + 2; ; {
		k := indexByteFrom(s, j, '}')
		if k < 0 || k+1 >= len(s) {
			return -1
		}
		if s[k+1] == '}' {
			return k + 2
		}
		j = k + 1
	}
}

func httpMatch(re *regexp.Regexp, s string, i int) int {
	if loc := re.FindStringIndex(s[i:]); loc != nil {
		return i + loc[1]
	}
	return -1
}

func httpValue(l *lexer, i int, k Kind) int {
	s := l.s
	if e := httpVarEnd(s, i); e > 0 {
		l.add(i, e, Number)
		return e
	}
	e := i + 1
	for e < len(s) && s[e] != '{' {
		e++
	}
	l.add(i, e, k)
	return e
}

func httpComment(l *lexer, i int) int {
	s := l.s
	if loc := httpDirective.FindStringSubmatchIndex(s[i:]); loc != nil {
		l.add(i, i+loc[4], Comment) // up to the "@"
		return i + loc[4]
	}
	if e := httpMatch(httpAtWord, s, i); e > 0 {
		l.add(i, e, Keyword)
		return e
	}
	l.add(i, len(s), Comment)
	return len(s)
}

func httpBeforeTok(l *lexer, i int, part *int, phase *int) int {
	s := l.s
	switch *part {
	case partValue:
		return httpValue(l, i, String)
	case partPath:
		return httpComment(l, i)
	}
	if isSpace(s[i]) {
		return i + 1
	}
	if s[i] == '#' || (s[i] == '/' && i+1 < len(s) && s[i+1] == '/') {
		*part = partPath
		return httpComment(l, i)
	}
	if e := httpMatch(httpDefName, s, i); e > 0 {
		l.add(i, e, Definition)
		return e
	}
	if s[i] == '=' {
		l.add(i, i+1, Punct)
		*part = partValue
		return i + 1
	}
	*phase = httpRequest
	return httpRequestTok(l, i)
}

func httpRequestTok(l *lexer, i int) int {
	s := l.s
	if isSpace(s[i]) {
		return i + 1
	}
	if e := httpVarEnd(s, i); e > 0 {
		l.add(i, e, Number)
		return e
	}
	if i == skipSpaces(s, 0) && isUpper(s[i]) {
		e := i
		for e < len(s) && isUpper(s[e]) {
			e++
		}
		if e < len(s) && isSpace(s[e]) && httpMethods[s[i:e]] {
			l.add(i, e, Keyword)
			return e
		}
	}
	if httpVersion.MatchString(s[i:]) {
		e := len(s)
		for e > i && isSpace(s[e-1]) {
			e--
		}
		l.add(i, e, Type)
		return len(s)
	}
	e := i + 1
	for e < len(s) && !isSpace(s[e]) && s[e] != '{' {
		e++
	}
	l.add(i, e, String)
	return e
}

func httpHeaderTok(l *lexer, i int, part *int, sol bool) int {
	s := l.s
	switch *part {
	case partValue:
		return httpValue(l, i, Plain)
	case partURL:
		return httpRequestTok(l, i)
	}
	if sol {
		if j := skipSpaces(s, 0); j > 0 && j < len(s) && (s[j] == '?' || s[j] == '&') {
			return j // indented query continuation
		}
	}
	if *part == partStart && (s[i] == '?' || s[i] == '&') {
		*part = partURL
		return httpRequestTok(l, i)
	}
	if j := skipSpaces(s, i); j < len(s) && (s[j] == '#' || (s[j] == '/' && j+1 < len(s) && s[j+1] == '/')) {
		l.add(i, len(s), Comment)
		return len(s)
	}
	if e := httpMatch(httpHdrName, s, i); e > 0 {
		c := e - 1
		n := c
		for n > i && isSpace(s[n-1]) {
			n--
		}
		l.add(i, n, Property)
		l.add(c, e, Punct)
		*part = partValue
		return e
	}
	if j := skipSpaces(s, i); j < len(s) && s[j] == ':' {
		l.add(j, j+1, Punct)
		*part = partValue
		return j + 1
	}
	return len(s) // invalid: Plain
}

func httpBodyTok(l *lexer, i int, part *int, sol bool, bodyLines int) int {
	s := l.s
	if *part == partPath {
		l.add(i, len(s), String)
		return len(s)
	}
	if sol && bodyLines == 1 && s[i] == '<' {
		e := i + 1
		if e < len(s) && s[e] == '@' {
			e++
		}
		if e < len(s) && isSpace(s[e]) && skipSpaces(s, e) < len(s) {
			l.add(i, e, Punct)
			*part = partPath
			return e
		}
	}
	if e := httpVarEnd(s, i); e > 0 {
		l.add(i, e, Number)
		return e
	}
	switch c := s[i]; {
	case c == '"':
		e, _ := l.quoted(i, '"', true, false, false, String)
		return e
	case isDigit(c) || c == '-':
		if e := httpMatch(httpNum, s, i); e > 0 {
			l.add(i, e, Number)
			return e
		}
	case c == 't' || c == 'f' || c == 'n':
		if e := httpMatch(httpLit, s, i); e > 0 {
			l.add(i, e, Number)
			return e
		}
	}
	return i + 1
}
