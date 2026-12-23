package projects

import (
	"regexp"
	"strings"
)

// Markdown's link definitions ("[label]: address (title)") are shown nowhere
// on the issue's page; "[//]: # (text)" is a common way to write a comment.
// An agent would read them, so what no reader of the page could see goes.

// blockStart is what may stand before a definition: quotes and list markers.
var blockStart = regexp.MustCompile(`^[ \t]*(?:(?:>|[-*+]|[0-9]{1,9}[.)])[ \t]*)*`)

var (
	brackets = regexp.MustCompile(`\[((?:[^\[\]\\]|\\.){1,999})\]:?`)
	defLabel = regexp.MustCompile(`^\[((?:[^\[\]\\]|\\.){1,999})\]:`)
	defDest  = regexp.MustCompile(`^[ \t]*(?:\n[ \t]*)?(<[^<>\n]*>|[^\s<][^\s]*)`)
	defTitle = regexp.MustCompile(`^(?:[ \t]+(?:\n[ \t]*)?|\n[ \t]*)(?:"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|\((?:[^()\\]|\\.)*\))[ \t]*(?:\n|$)`)
	restLine = regexp.MustCompile(`^[ \t]*(?:\n|$)`)
	fence    = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
	blank    = regexp.MustCompile(`\n[ \t>]*\n`)
)

// stripDefinitions removes the hidden parts of link definitions outside
// fenced code: the whole definition when nothing in the text uses its label,
// else only its title. n is how many held something hidden.
func stripDefinitions(s string) (out string, n int) {
	used := map[string]bool{}
	for _, m := range brackets.FindAllStringSubmatch(s, -1) {
		if !strings.HasSuffix(m[0], ":") {
			used[strings.ToLower(m[1])] = true
		}
	}
	var b strings.Builder
	fenced := ""
	for rest := s; rest != ""; {
		line, after, _ := strings.Cut(rest, "\n")
		if m := fence.FindStringSubmatch(line); m != nil {
			switch {
			case fenced == "" && !(m[1][0] == '`' && strings.Contains(m[2], "`")):
				fenced = m[1]
			case fenced != "" && strings.HasPrefix(m[1], fenced) && strings.TrimSpace(m[2]) == "":
				fenced = ""
			}
		} else if fenced == "" {
			if length, keep := definition(rest, used); length > 0 {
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

// definition reads a link definition at the start of rest: its length (0:
// there is none) and what stays of it, given the labels the text uses.
func definition(rest string, used map[string]bool) (length int, keep string) {
	at := len(blockStart.FindString(rest))
	label := defLabel.FindStringSubmatch(rest[at:])
	if label == nil || strings.TrimSpace(label[1]) == "" || strings.Contains(label[1], "\n\n") {
		return 0, ""
	}
	at += len(label[0])
	dest := defDest.FindString(rest[at:])
	if dest == "" {
		return 0, ""
	}
	at += len(dest)
	end := at
	if t := defTitle.FindString(rest[at:]); t != "" && !blank.MatchString(strings.TrimRight(t, " \t\n")) {
		end += len(t)
	} else if e := restLine.FindString(rest[at:]); e != "" || rest[at:] == "" {
		end += len(e)
	} else {
		return 0, "" // more words: a line of text that everybody sees
	}
	if used[strings.ToLower(label[1])] {
		return end, rest[:at]
	}
	return end, ""
}
