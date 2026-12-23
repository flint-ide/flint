package projects

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"flint/internal/redact"
	"flint/internal/textsafe"
)

// Import of issues as items (docs/design/project-issues.md, "Import"). Issue
// text is untrusted input: it becomes plain text that the item parser
// accepts and that an agent reads as it is shown. These functions are pure.

// maxExcerpt bounds the preview's text of an issue (a row's tooltip).
const maxExcerpt = 300

// cleanTitle is an issue's title as an item's: plain, secrets redacted,
// spaces collapsed, at most MaxTitle characters, "Issue #N" when nothing is
// left.
func cleanTitle(title, id string) string {
	t := strings.Join(strings.Fields(redact.Secrets(textsafe.Plain(title))), " ")
	if utf8.RuneCountInString(t) > MaxTitle {
		t = strings.TrimSpace(string([]rune(t)[:MaxTitle-1])) + "…"
	}
	if t == "" {
		t = "Issue #" + id
	}
	return t
}

// stripComments removes HTML comments (an unclosed one to the end): GitHub
// hides them from the person who reads the issue, an agent would read them.
func stripComments(s string) (string, int) {
	n := 0
	var b strings.Builder
	for {
		i := strings.Index(s, "<!--")
		if i < 0 {
			b.WriteString(s)
			return b.String(), n
		}
		n++
		b.WriteString(s[:i])
		j := strings.Index(s[i+4:], "-->")
		if j < 0 {
			return b.String(), n
		}
		s = s[i+4+j+3:]
	}
}

// stripHidden removes what GitHub shows nobody: HTML comments and link
// definitions.
func stripHidden(s string) (out string, comments, definitions int) {
	s, comments = stripComments(s)
	s, definitions = stripDefinitions(s)
	return s, comments, definitions
}

// cleanBody is an issue's text as an item's body, for a title of titleLen
// bytes: hidden parts removed (and said so), plain, redacted, fence-safe, and
// cut so title and body stay within MaxDescription, at a line end where
// possible, with a pointer to the issue. cut says GitHub's text was cut
// already (the client keeps at most github.MaxIssueBody).
func cleanBody(body, url string, cut bool, titleLen int) string {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body, comments, definitions := stripHidden(body)
	body = textsafe.FenceSafe(redact.Secrets(textsafe.Plain(body)))
	body = strings.TrimSpace(body)
	var tail string
	if comments > 0 {
		tail = fmt.Sprintf("\n\n(Flint removed %d HTML comment%s from the issue's text: GitHub doesn't show them.)", comments, plural(comments, "", "s"))
	}
	if definitions > 0 {
		tail += fmt.Sprintf("\n\n(Flint removed %d hidden link definition%s from the issue's text: GitHub doesn't show them.)", definitions, plural(definitions, "", "s"))
	}
	budget := MaxDescription - titleLen - len("\n\n")
	more := fmt.Sprintf("\n\n[…the issue's text is longer: %s]", url)
	if cut || len(body)+len(tail) > budget {
		room := budget - len(tail) - len(more)
		body = cutAtLine(body, room)
		tail += more
	}
	return strings.TrimSpace(body + tail)
}

// cutAtLine cuts s to at most n bytes, at the last line end in its second
// half when there is one, else on a character boundary.
func cutAtLine(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = cutBytes(s, n)
	if i := strings.LastIndexByte(s, '\n'); i > n/2 {
		s = s[:i]
	}
	return strings.TrimRight(s, " \t\n")
}

// cleanLabels are an issue's labels as the item's: plain, commas made
// spaces, at most maxLabelLen characters each, none twice, at most
// MaxLabels (dropped says how many more there were).
func cleanLabels(labels []string) (out []string, dropped int) {
	out = []string{}
	for _, l := range labels {
		l = strings.Join(strings.Fields(strings.ReplaceAll(textsafe.Plain(l), ",", " ")), " ")
		if utf8.RuneCountInString(l) > maxLabelLen {
			l = strings.TrimSpace(string([]rune(l)[:maxLabelLen]))
		}
		if l == "" || slices.Contains(out, l) {
			continue
		}
		if len(out) == MaxLabels {
			dropped++
			continue
		}
		out = append(out, l)
	}
	return out, dropped
}

// excerpt is the start of an issue's text for the preview: plain,
// without comments, redacted, on one line.
func excerpt(body string) string {
	body, _, _ = stripHidden(body)
	s := strings.Join(strings.Fields(redact.Secrets(textsafe.Plain(body))), " ")
	if utf8.RuneCountInString(s) > maxExcerpt {
		s = string([]rune(s)[:maxExcerpt]) + "…"
	}
	return s
}

// issueItem is what an import writes for an issue.
type issueItem struct {
	Title, Body, Status string
	Labels              []string
	Dropped             int
	Sync                syncBase
	// Note is said to the user: a closed issue that is not finished work.
	Note string
}

// itemFromIssue cleans an issue into an item's parts.
func itemFromIssue(is TrackerIssue) issueItem {
	title := cleanTitle(is.Title, is.Ref.ID)
	labels, dropped := cleanLabels(is.Labels)
	status, note := StatusTodo, ""
	switch {
	case closedAsDone(is.State, is.Reason):
		status = StatusDone
	case is.State == issueClosed:
		note = fmt.Sprintf("%s was closed %s: imported in todo", is.Ref, reasonText(is.Reason))
	}
	return issueItem{
		Title: title, Body: cleanBody(is.Body, is.URL, is.BodyCut, len(title)), Status: status, Labels: labels, Dropped: dropped, Note: note,
		Sync: syncBase{State: issueState(is.State), Hash: titleHash(title), OK: true},
	}
}

// cleanNote is a proposed or outside key's text: one plain line, bounded.
func cleanNote(s string) string {
	s = strings.Join(strings.Fields(textsafe.Plain(s)), " ")
	if utf8.RuneCountInString(s) > maxNote {
		s = strings.TrimSpace(string([]rune(s)[:maxNote-1])) + "…"
	}
	return s
}

func issueState(s string) string {
	if s == issueClosed {
		return issueClosed
	}
	return issueOpen
}

// BuildIssueItemFile writes the item file of an imported issue for project
// c: the item works in repo (a name of c), is linked to the issue, and
// starts in todo (done for an issue closed as completed). The file is checked with the
// parser: it says exactly what was meant, or it is refused.
func BuildIssueItemFile(id, repo string, is TrackerIssue, c Config) ([]byte, error) {
	if is.Ref.IsZero() {
		return nil, errors.New("the issue has no reference")
	}
	parts := itemFromIssue(is)
	var b strings.Builder
	b.WriteString("---\ntitle: " + titleValue(parts.Title) + "\nstatus: " + parts.Status + "\npriority: " + PriorityNormal + "\n")
	if repo != "" {
		b.WriteString("repos: " + repo + "\n")
	}
	if len(parts.Labels) > 0 {
		b.WriteString("labels: " + strings.Join(parts.Labels, ", ") + "\n")
	}
	b.WriteString("issue: " + is.Ref.String() + "\nissue-sync: " + parts.Sync.String() + "\n")
	for _, n := range []struct{ key, text string }{{"proposed", is.Proposed}, {"outside", is.Outside}} {
		if n.text != "" {
			b.WriteString(n.key + ": " + titleValue(cleanNote(n.text)) + "\n")
		}
	}
	b.WriteString("---\n")
	if parts.Body != "" {
		b.WriteString(parts.Body + "\n")
	}
	data := []byte(b.String())
	it, err := ParseItem(id, data, c)
	if err != nil {
		return nil, err
	}
	if it.Title != parts.Title || it.Body != parts.Body || it.Status != parts.Status || !slices.Equal(it.Labels, parts.Labels) ||
		it.Issue.key() != is.Ref.key() || it.IssueSync != parts.Sync {
		return nil, errors.New("the issue can't be written as an item")
	}
	return data, nil
}

// checkNumbers checks the issue numbers of an import: at least one, at
// most max, none twice, each a valid number.
func checkNumbers(numbers []int, max int) error {
	switch {
	case len(numbers) == 0:
		return errors.New("choose the issues to import")
	case len(numbers) > max:
		return fmt.Errorf("at most %d issues at a time", max)
	}
	seen := map[int]bool{}
	for _, n := range numbers {
		if _, err := ParseIssueRef("x/y#" + strconv.Itoa(n)); err != nil {
			return fmt.Errorf("%d is not an issue number", n)
		}
		if seen[n] {
			return fmt.Errorf("issue %d is listed twice", n)
		}
		seen[n] = true
	}
	return nil
}
