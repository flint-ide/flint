package workflows

import (
	"regexp"
	"strings"

	"flint/internal/cli"
	"flint/internal/textsafe"
)

// Acceptance criteria (docs/design/evidence.md): the list under the heading
// "Acceptance criteria" of a run's task text. It is read once, when the run
// is made, and stored with it, so nothing an agent edits during the run
// changes what the run is measured by.

const (
	// MaxCriteria bounds the criteria of a run; further ones are counted.
	MaxCriteria = 20
	// MaxCriterion bounds one criterion, in characters.
	MaxCriterion = 500
)

var (
	// mdHeading is a Markdown heading, with its text.
	mdHeading = regexp.MustCompile(`^ {0,3}#{1,6}[ \t]+(.*?)[ \t]*#*[ \t]*$`)
	// mdItem is a list item: its indent, marker and text.
	mdItem = regexp.MustCompile(`^([ \t]*)(?:[-*+]|\d{1,9}[.)])(?:[ \t]+(.*))?$`)
	// mdCheckbox starts a task list item. It is dropped, ticked or not: a
	// tick in a file is nobody's evidence.
	mdCheckbox = regexp.MustCompile(`^\[[ xX]\](?:[ \t]+|$)`)
)

// parseCriteria is the list under the first heading "Acceptance criteria"
// of text, up to the next heading, and how many items past MaxCriteria were
// left out. Text that is no part of an item is ignored.
func parseCriteria(text string) (list []string, cut int) {
	var item []string // the open item's lines; nil: none is open
	indent, blank := 0, false
	done := func() {
		c := cli.Cut(oneLine(textsafe.Plain(strings.Join(item, " "))), MaxCriterion)
		item = nil
		switch {
		case c == "":
		case len(list) == MaxCriteria:
			cut++
		default:
			list = append(list, c)
		}
	}
	inside, fence := false, ""
	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if m := strings.TrimLeft(trimmed, "`"); len(trimmed)-len(m) >= 3 {
			fence = trimmed[:len(trimmed)-len(m)]
			continue
		} else if m := strings.TrimLeft(trimmed, "~"); len(trimmed)-len(m) >= 3 {
			fence = trimmed[:len(trimmed)-len(m)]
			continue
		}
		if m := mdHeading.FindStringSubmatch(line); m != nil {
			if inside {
				break
			}
			inside = strings.EqualFold(strings.TrimSuffix(strings.Trim(m[1], "*_ "), ":"), "acceptance criteria")
			continue
		}
		if !inside {
			continue
		}
		if trimmed == "" {
			blank = true
			continue
		}
		depth := len(line) - len(strings.TrimLeft(line, " \t"))
		m := mdItem.FindStringSubmatch(line)
		switch {
		case m != nil && (item == nil || depth <= indent):
			done()
			item, indent = []string{mdCheckbox.ReplaceAllString(m[2], "")}, depth
		case item == nil:
		case m != nil: // a nested item belongs to the one above
			item = append(item, mdCheckbox.ReplaceAllString(m[2], ""))
		case depth > indent || !blank:
			item = append(item, trimmed)
		default: // a paragraph after the list
			done()
		}
		blank = false
	}
	done()
	return list, cut
}
