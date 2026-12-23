package projects

import (
	"regexp"
	"strings"
)

// Markdown's link definitions ("[label]: address (title)") are shown nowhere
// on the issue's page; "[//]: # (text)" is a common way to write a comment.
// An agent would read them, so what no reader of the page could see goes.

var (
	// blockStart is what may stand before a definition: quotes and list
	// markers.
	blockStart = regexp.MustCompile(`^[ \t]*(?:(?:>|[-*+]|[0-9]{1,9}[.)])[ \t]*)*`)
	fence      = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
)

// maxDefLabel is Markdown's bound of a label.
const maxDefLabel = 999

// stripDefinitions removes the hidden parts of link definitions outside
// fenced code: the whole definition when nothing in the text uses its label,
// else only its title. n is how many held something hidden.
func stripDefinitions(s string) (out string, n int) {
	used := map[string]bool{}
	for i := 0; i < len(s); i++ {
		if n := labelEnd(s[i:]); n > 0 && !strings.HasPrefix(s[i+n:], ":") {
			used[strings.ToLower(s[i:i+n])] = true
		}
	}
	var b strings.Builder
	fenced := ""
	for rest := s; rest != ""; {
		line, after, _ := strings.Cut(rest, "\n")
		var m []string
		if strings.Contains(line, "```") || strings.Contains(line, "~~~") {
			m = fence.FindStringSubmatch(line)
		}
		if m != nil {
			switch {
			case fenced == "" && !(m[1][0] == '`' && strings.Contains(m[2], "`")):
				fenced = m[1]
			case fenced != "" && strings.HasPrefix(m[1], fenced) && strings.TrimSpace(m[2]) == "":
				fenced = ""
			}
		} else if fenced == "" && strings.Contains(line, "[") {
			if length, keep := definition(rest, len(line), used); length > 0 {
				if strings.TrimRight(rest[:length], "\n") != keep {
					n++
				}
				if keep != "" {
					b.WriteString(keep + "\n")
				}
				rest = rest[length:]
				continue
			}
		}
		b.WriteString(rest[:len(rest)-len(after)])
		rest = after
	}
	return b.String(), n
}

// definition reads a link definition at the start of rest, whose first line
// is lineLen long: its length (0: there is none) and what stays of it, given
// the labels the text uses. It is a hand-written scan, not regexps, so a long
// hostile text costs no more than its length.
func definition(rest string, lineLen int, used map[string]bool) (length int, keep string) {
	at := len(blockStart.FindString(rest[:lineLen]))
	n := labelEnd(rest[at:])
	if n == 0 || !strings.HasPrefix(rest[at+n:], ":") {
		return 0, ""
	}
	label := rest[at : at+n]
	at += n + 1
	if n = addressEnd(rest[at:]); n == 0 {
		return 0, ""
	}
	at += n
	end := at
	if n = titleEnd(rest[at:]); n > 0 {
		end += n
	} else if n = lineEnd(rest[at:]); n >= 0 {
		end += n
	} else {
		return 0, "" // more words: a line of text that everybody sees
	}
	if used[strings.ToLower(label)] {
		return end, rest[:at]
	}
	return end, ""
}

// labelEnd is the length of the "[label]" s starts with, 0 for none.
func labelEnd(s string) int {
	if s == "" || s[0] != '[' {
		return 0
	}
	for i, chars := 1, 0; i < len(s) && chars <= maxDefLabel; i++ {
		switch c := s[i]; {
		case c == '\\':
			i++
		case c == '[':
			return 0
		case c == ']':
			if strings.TrimSpace(s[1:i]) == "" {
				return 0
			}
			return i + 1
		case c&0xC0 == 0x80: // inside a character
			continue
		}
		chars++
	}
	return 0
}

// skipSpace is the length of the spaces s starts with, over at most one line
// end.
func skipSpace(s string) int {
	n := len(s) - len(strings.TrimLeft(s, " \t"))
	if n < len(s) && s[n] == '\n' {
		n++
		n += len(s[n:]) - len(strings.TrimLeft(s[n:], " \t"))
	}
	return n
}

// lineEnd is the length of s up to the end of a line with nothing on it, -1
// when there is something.
func lineEnd(s string) int {
	n := len(s) - len(strings.TrimLeft(s, " \t"))
	switch {
	case n == len(s):
		return n
	case s[n] == '\n':
		return n + 1
	}
	return -1
}

// addressEnd is the length of a definition's address with the space before
// it, 0 for none.
func addressEnd(s string) int {
	at := skipSpace(s)
	s = s[at:]
	if strings.HasPrefix(s, "<") {
		if n := strings.IndexAny(s, ">\n"); n > 0 && s[n] == '>' {
			return at + n + 1
		}
		return 0
	}
	n := strings.IndexAny(s, " \t\n")
	if n < 0 {
		n = len(s)
	}
	if n == 0 {
		return 0
	}
	return at + n
}

// titleEnd is the length of a definition's title with the space before it and
// the rest of its last line, 0 for none. A title holds no blank line.
func titleEnd(s string) int {
	at := skipSpace(s)
	if at == 0 || at == len(s) {
		return 0
	}
	open, end := s[at], s[at]
	switch open {
	case '"', '\'':
	case '(':
		end = ')'
	default:
		return 0
	}
	for i := at + 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case end:
			if n := lineEnd(s[i+1:]); n >= 0 {
				return i + 1 + n
			}
			return 0
		case '(':
			if open == '(' {
				return 0
			}
		case '\n':
			if strings.HasPrefix(strings.TrimLeft(s[i+1:], " \t>"), "\n") {
				return 0
			}
		}
	}
	return 0
}
