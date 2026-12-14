package syntax

// lexer collects the spans of one line. Spans must be added in increasing
// order; Plain spans are dropped (uncovered bytes are Plain) and adjacent
// spans of one kind are merged.
type lexer struct {
	s   string
	out []Span
}

func (l *lexer) add(a, b int, k Kind) {
	if b <= a || k == Plain {
		return
	}
	if n := len(l.out); n > 0 {
		if p := &l.out[n-1]; int(p.End) == a && p.Kind == k {
			p.End = int32(b)
			return
		}
	}
	l.out = append(l.out, Span{int32(a), int32(b), k})
}

// addShifted appends the spans inner produced for a substring that starts
// at off in the line (out[from:] are the new ones).
func (l *lexer) addShifted(from, off int) {
	for i := from; i < len(l.out); i++ {
		l.out[i].Start += int32(off)
		l.out[i].End += int32(off)
	}
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v' }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isHex(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func isUpper(c byte) bool { return c >= 'A' && c <= 'Z' }

// skipSpaces returns the index of the first non-space byte at or after i.
func skipSpaces(s string, i int) int {
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	return i
}

// identEnd returns the end of the identifier starting at i (letters, digits,
// '_' and non-ASCII bytes; also '$' when dollar is set).
func identEnd(s string, i int, dollar bool) int {
	for i < len(s) && (isIdent(s[i]) || (dollar && s[i] == '$')) {
		i++
	}
	return i
}

// numEnd returns the end of the numeric literal starting at s[i] (a digit,
// or '.' before a digit): 0x/0b/0o forms, '_' separators, a fraction, an
// exponent and a trailing suffix (n, u8, j, ...).
func numEnd(s string, i int) int {
	j := i
	if s[j] == '0' && j+1 < len(s) && (s[j+1] == 'x' || s[j+1] == 'X' || s[j+1] == 'b' || s[j+1] == 'B' || s[j+1] == 'o' || s[j+1] == 'O') {
		j += 2
		for j < len(s) && (isHex(s[j]) || s[j] == '_') {
			j++
		}
		return identEnd(s, j, false)
	}
	for j < len(s) && (isDigit(s[j]) || s[j] == '_') {
		j++
	}
	if j < len(s) && s[j] == '.' {
		switch {
		case j+1 < len(s) && isDigit(s[j+1]):
			j++
		case j+1 >= len(s) || !(isIdentStart(s[j+1]) || s[j+1] == '.'):
			j++
		}
		for j < len(s) && (isDigit(s[j]) || s[j] == '_') {
			j++
		}
	}
	if j < len(s) && (s[j] == 'e' || s[j] == 'E') {
		k := j + 1
		if k < len(s) && (s[k] == '+' || s[k] == '-') {
			k++
		}
		if k < len(s) && isDigit(s[k]) {
			for k < len(s) && (isDigit(s[k]) || s[k] == '_') {
				k++
			}
			j = k
		}
	}
	return identEnd(s, j, false)
}

// stackState is a small bracket stack kept in a State: the low 4 bits are
// the depth (at most 15), the bits above are one flag per open bracket (the
// top is bit depth-1). Overflow is ignored; popping an empty stack is a
// no-op, so unbalanced text never breaks anything.
type stackState uint32

func (b stackState) depth() int { return int(b & 15) }

func (b stackState) push(flag bool) stackState {
	d := b & 15
	if d == 15 {
		return b
	}
	b &^= 1 << (4 + d)
	if flag {
		b |= 1 << (4 + d)
	}
	return b&^15 | (d + 1)
}

// top returns the flag of the innermost bracket (false when empty).
func (b stackState) top() bool {
	d := b & 15
	return d > 0 && b&(1<<(3+d)) != 0
}

func (b stackState) pop() stackState {
	d := b & 15
	if d == 0 {
		return b
	}
	return b&^(1<<(3+d))&^15 | (d - 1)
}

func wordSet(words string) map[string]bool {
	m := map[string]bool{}
	start := -1
	for i := 0; i <= len(words); i++ {
		if i == len(words) || words[i] == ' ' || words[i] == '\n' {
			if start >= 0 {
				m[words[start:i]] = true
				start = -1
			}
		} else if start < 0 {
			start = i
		}
	}
	return m
}

func lowerASCII(s string) string {
	for i := 0; i < len(s); i++ {
		if isUpper(s[i]) {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if isUpper(b[j]) {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

// hasPrefixFold reports whether s[i:] starts with the lower-case ASCII
// string p, ignoring case.
func hasPrefixFold(s string, i int, p string) bool {
	if i+len(p) > len(s) {
		return false
	}
	for k := 0; k < len(p); k++ {
		c := s[i+k]
		if isUpper(c) {
			c += 'a' - 'A'
		}
		if c != p[k] {
			return false
		}
	}
	return true
}

// indexFold finds the lower-case ASCII string p in s from i, ignoring case.
func indexFold(s string, i int, p string) int {
	for ; i+len(p) <= len(s); i++ {
		if hasPrefixFold(s, i, p) {
			return i
		}
	}
	return -1
}

// escEnd returns the end of the escape sequence whose backslash is at s[i]:
// the backslash and the whole character after it (never a part of a UTF-8
// sequence), or len(s).
func escEnd(s string, i int) int {
	i++
	if i >= len(s) {
		return len(s)
	}
	i++
	for i < len(s) && s[i]&0xC0 == 0x80 {
		i++
	}
	return i
}

// quoted scans a string literal that starts with quote at s[i]: it returns
// the end (after the closing quote, or len(s) when unterminated) and whether
// it was closed. With backslash, "\x" escapes are skipped; with double, a
// doubled quote is an escape. Escapes are emitted as Plain gaps when l is
// not nil and plainEsc is set; otherwise the whole run is one span.
func (l *lexer) quoted(i int, quote byte, backslash, double, plainEsc bool, k Kind) (int, bool) {
	s := l.s
	seg := i
	j := i + 1
	for j < len(s) {
		c := s[j]
		switch {
		case c == '\\' && backslash:
			if plainEsc {
				l.add(seg, j, k)
				seg = escEnd(s, j)
			}
			j = escEnd(s, j)
			continue
		case c == quote:
			if double && j+1 < len(s) && s[j+1] == quote {
				j += 2
				continue
			}
			l.add(seg, j+1, k)
			return j + 1, true
		}
		j++
	}
	if j > len(s) {
		j = len(s)
	}
	l.add(seg, len(s), k)
	return len(s), false
}
