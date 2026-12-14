package github

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	gh "flint/internal/github"
)

// The pure helpers of the area: ports of frontend/src/lib/prReview.ts,
// lib/ci.ts (the parts that don't hand work to an agent), lib/prMenu.ts and
// lib/pathLinks.ts. No drawing and no I/O here.

// Rollup is the state of all checks together, like GitHub's commit status
// (prReview.ts Rollup, ci.ts CIState): "success", "failure", "pending" or
// "none".
type Rollup string

const (
	RollupSuccess Rollup = "success"
	RollupFailure Rollup = "failure"
	RollupPending Rollup = "pending"
	RollupNone    Rollup = "none"
)

// Glyph is the rollup's mark (prReview.ts ROLLUP_GLYPH).
func (r Rollup) Glyph() string {
	switch r {
	case RollupSuccess:
		return "✓"
	case RollupFailure:
		return "✗"
	case RollupPending:
		return "●"
	}
	return ""
}

// ColorVar is the theme colour of the rollup's mark (style.css .pr-ci).
func (r Rollup) ColorVar() string {
	switch r {
	case RollupSuccess:
		return "--ok"
	case RollupFailure:
		return "--danger"
	case RollupPending:
		return "--accent"
	}
	return "--fg-faint"
}

// CountChecks counts checks by state; unknown states count as neutral
// (prReview.ts countChecks).
func CountChecks(checks []gh.Check) gh.CheckCounts {
	var n gh.CheckCounts
	for _, c := range checks {
		switch c.State {
		case "success":
			n.Success++
		case "failure":
			n.Failure++
		case "pending":
			n.Pending++
		case "skipped":
			n.Skipped++
		default:
			n.Neutral++
		}
	}
	return n
}

// RollupOf: any failure fails; otherwise anything running is pending;
// skipped and neutral checks pass (prReview.ts rollup).
func RollupOf(n gh.CheckCounts) Rollup {
	switch {
	case n.Failure > 0:
		return RollupFailure
	case n.Pending > 0:
		return RollupPending
	case n.Success+n.Skipped+n.Neutral > 0:
		return RollupSuccess
	}
	return RollupNone
}

// CIStateOf is the state of a branch's pull request checks; none without a
// pull request (ci.ts ciState).
func CIStateOf(b *gh.BranchChecks) Rollup {
	if b == nil || b.PR == nil {
		return RollupNone
	}
	return RollupOf(b.Counts)
}

// CITransition is what a change of state is worth telling about: "failed",
// "passed" or "" (ci.ts ciTransition).
func CITransition(prev, next Rollup) string {
	if prev == "" || prev == next {
		return ""
	}
	if next == RollupFailure {
		return "failed"
	}
	if next == RollupSuccess && (prev == RollupPending || prev == RollupFailure) {
		return "passed"
	}
	return ""
}

// ChecksSummary is "2 failing, 1 pending, 5 successful" (prReview.ts
// checksSummary).
func ChecksSummary(n gh.CheckCounts) string {
	var parts []string
	add := func(k int, s string) {
		if k > 0 {
			parts = append(parts, strconv.Itoa(k)+" "+s)
		}
	}
	add(n.Failure, "failing")
	add(n.Pending, "pending")
	add(n.Success, "successful")
	add(n.Skipped, "skipped")
	add(n.Neutral, "neutral")
	if len(parts) == 0 {
		return "No checks"
	}
	return strings.Join(parts, ", ")
}

// CheckName is "Workflow / check" (ci.ts checkName).
func CheckName(c gh.Check) string {
	if c.Workflow != "" {
		return c.Workflow + " / " + c.Name
	}
	return c.Name
}

// GlyphIcon is the icon (widgets/icons) a mark is drawn with: the Go font
// has none of these glyphs.
func GlyphIcon(glyph string) string {
	switch glyph {
	case "✓":
		return "check"
	case "✗":
		return "x"
	case "●":
		return "dot"
	case "–":
		return "minus"
	}
	return ""
}

// CheckGlyph is a single check's mark in the Checks list (PullRequestView.tsx).
func CheckGlyph(state string) string {
	switch state {
	case "success":
		return "✓"
	case "failure":
		return "✗"
	case "pending":
		return "●"
	}
	return "–"
}

// CheckStatusText is the muted state at the end of a check's row:
// conclusion or status, lower case, underscores as spaces.
func CheckStatusText(c gh.Check) string {
	s := c.Conclusion
	if s == "" {
		s = c.Status
	}
	return strings.ReplaceAll(strings.ToLower(s), "_", " ")
}

// Tone is a badge's colour (prReview.ts BadgeTone).
type Tone uint8

const (
	ToneOK Tone = iota
	ToneBad
	TonePending
	ToneMuted
	ToneMerged
)

// Badge is a pull request's state badge.
type Badge struct {
	Label string
	Tone  Tone
}

// StateBadge is merged / closed / draft first, then the review decision;
// ok is false for none (prReview.ts stateBadge).
func StateBadge(state string, draft bool, reviewDecision string) (Badge, bool) {
	switch {
	case state == "MERGED":
		return Badge{"Merged", ToneMerged}, true
	case state == "CLOSED":
		return Badge{"Closed", ToneBad}, true
	case draft:
		return Badge{"Draft", ToneMuted}, true
	}
	return ReviewBadge(reviewDecision)
}

// ReviewBadge is the badge of a review decision (prReview.ts reviewBadge).
func ReviewBadge(decision string) (Badge, bool) {
	switch decision {
	case "APPROVED":
		return Badge{"Approved", ToneOK}, true
	case "CHANGES_REQUESTED":
		return Badge{"Changes requested", ToneBad}, true
	case "REVIEW_REQUIRED":
		return Badge{"Review required", TonePending}, true
	}
	return Badge{}, false
}

// ReviewStateLabel is a submitted review's state as GitHub words it
// (prReview.ts reviewStateLabel).
func ReviewStateLabel(state string) string {
	switch state {
	case "APPROVED":
		return "approved"
	case "CHANGES_REQUESTED":
		return "requested changes"
	case "DISMISSED":
		return "review dismissed"
	}
	return "commented"
}

// TimeAgo is "just now", "5m ago", "3h ago", "2d ago", else the date; ""
// for a time it can't read (prReview.ts timeAgo).
func TimeAgo(iso string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return ""
	}
	s := max(0, int64(now.Sub(t).Round(time.Second)/time.Second))
	switch {
	case s < 60:
		return "just now"
	case s < 3600:
		return strconv.FormatInt(s/60, 10) + "m ago"
	case s < 86400:
		return strconv.FormatInt(s/3600, 10) + "h ago"
	case s < 30*86400:
		return strconv.FormatInt(s/86400, 10) + "d ago"
	}
	return t.UTC().Format("2006-01-02")
}

// SearchPullRequests keeps the pull requests every word of query matches:
// in the title (any case) or in the number; "#12" means only a number that
// starts with 12 (prReview.ts searchPullRequests).
func SearchPullRequests(items []gh.PullRequest, query string) []gh.PullRequest {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return slices.Clone(items)
	}
	var out []gh.PullRequest
	for _, pr := range items {
		title, number := strings.ToLower(pr.Title), strconv.Itoa(pr.Number)
		ok := true
		for _, w := range words {
			if n, num := strings.CutPrefix(w, "#"); num {
				ok = strings.HasPrefix(number, n)
			} else {
				ok = strings.Contains(title, w) || strings.Contains(number, w)
			}
			if !ok {
				break
			}
		}
		if ok {
			out = append(out, pr)
		}
	}
	return out
}

// ThreadCount is the open and resolved review threads of a file.
type ThreadCount struct{ Open, Resolved int }

// ThreadCounts counts review threads per file path (prReview.ts threadCounts).
func ThreadCounts(threads []gh.Thread) map[string]ThreadCount {
	out := map[string]ThreadCount{}
	for _, t := range threads {
		c := out[t.Path]
		if t.Resolved {
			c.Resolved++
		} else {
			c.Open++
		}
		out[t.Path] = c
	}
	return out
}

// Side of a diff: "LEFT" (base) or "RIGHT" (head), as GitHub names them.
const (
	SideLeft  = "LEFT"
	SideRight = "RIGHT"
)

// Anchor is a line with review threads on it.
type Anchor struct {
	Side      string // SideLeft or SideRight
	Line      int    // 1-based on Side
	ThreadIDs []string
}

// PlaceThreads groups a file's threads by the line they are on, base side
// first, then by line. Threads without a line on the current diff
// (outdated, file-level, past the end) are detached (prReview.ts
// placeThreads, without the editor's spacers).
func PlaceThreads(threads []gh.Thread, linesA, linesB int) (anchors []Anchor, detached []string) {
	idx := map[[2]int]int{}
	for _, t := range threads {
		side, n := SideRight, linesB
		if t.Side == SideLeft {
			side, n = SideLeft, linesA
		}
		if t.FileLevel || t.Line < 1 || t.Line > n {
			detached = append(detached, t.ID)
			continue
		}
		k := [2]int{sideIndex(side), t.Line}
		if i, ok := idx[k]; ok {
			anchors[i].ThreadIDs = append(anchors[i].ThreadIDs, t.ID)
			continue
		}
		idx[k] = len(anchors)
		anchors = append(anchors, Anchor{Side: side, Line: t.Line, ThreadIDs: []string{t.ID}})
	}
	slices.SortStableFunc(anchors, func(x, y Anchor) int {
		if x.Side != y.Side {
			return sideIndex(x.Side) - sideIndex(y.Side)
		}
		return x.Line - y.Line
	})
	return anchors, detached
}

func sideIndex(side string) int {
	if side == SideLeft {
		return 0
	}
	return 1
}

// IsCommentable reports whether a 1-based line lies in one of the ranges
// GitHub accepts comments on (prReview.ts isCommentable).
func IsCommentable(ranges []gh.LineRange, line int) bool {
	for _, r := range ranges {
		if line >= r.From && line <= r.To {
			return true
		}
	}
	return false
}

// SideName is "base" or "head" for a side.
func SideName(side string) string {
	if side == SideLeft {
		return "base"
	}
	return "head"
}

// DetachedLabel is shown above a thread that isn't on the diff
// (PullRequestDiffView.tsx DetachedThreads).
func DetachedLabel(t gh.Thread) string {
	if t.FileLevel {
		return "File"
	}
	line := "?"
	if t.OriginalLine > 0 {
		line = strconv.Itoa(t.OriginalLine)
	}
	return "Outdated · " + SideName(t.Side) + " line " + line
}

// Plural is "1 comment" / "2 comments".
func Plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

// FirstLine is the first line of s.
func FirstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// ShortOID is the first 7 characters of a commit id.
func ShortOID(oid string) string {
	if len(oid) > 7 {
		return oid[:7]
	}
	return oid
}

// StatusLetter and StatusKind are a changed file's mark and its change
// colour (PullRequestView.tsx STATUS_LETTER, STATUS_KIND).
func StatusLetter(status string) string {
	switch status {
	case "added":
		return "A"
	case "removed":
		return "D"
	case "renamed":
		return "R"
	case "copied":
		return "C"
	case "changed":
		return "T"
	}
	return "M"
}

// StatusColorVar is the theme colour of a changed file's letter (the
// change-kind classes of style.css, PullRequestView.tsx STATUS_KIND: added
// --ok, removed --fg-faint, renamed and copied have no class of their own and
// keep --fg, the rest are modified, --info).
func StatusColorVar(status string) string {
	switch status {
	case "added":
		return "--ok"
	case "removed":
		return "--fg-faint"
	case "renamed", "copied":
		return "--fg"
	}
	return "--info"
}

// HeadLabel is the head branch, owner:branch for a fork's
// (PullRequestView.tsx).
func HeadLabel(d gh.Details) string {
	if d.CrossRepository && d.HeadOwner != "" {
		return d.HeadOwner + ":" + d.HeadRef
	}
	return d.HeadRef
}

// SubmitToast is the toast after a submitted review (pullRequests.ts
// submitReview).
func SubmitToast(event string, number int) string {
	n := "#" + strconv.Itoa(number)
	switch event {
	case "APPROVE":
		return "Approved " + n
	case "REQUEST_CHANGES":
		return "Requested changes on " + n
	}
	return "Review submitted on " + n
}

// DiscardQuestion is the confirmation of Discard (pullRequests.ts discardReview).
func DiscardQuestion(comments int) string {
	what := "its " + strconv.Itoa(comments) + " comments"
	if comments == 1 {
		what = "its comment"
	}
	return "Discard your pending review and " + what + "?"
}

// IsSignInError reports whether an error means "no GitHub account"
// (lib/githubSettings.ts isSignInError).
func IsSignInError(msg string) bool {
	return strings.Contains(strings.ToLower(msg), "not signed in to github")
}

// IsWebURL reports whether u is an http(s) link (pullRequests.ts openInBrowser).
func IsWebURL(u string) bool {
	l := strings.ToLower(u)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

// MaxPollErrors: failed reads in a row after which polling stops until a
// refresh (ci.ts MAX_POLL_ERRORS).
const MaxPollErrors = 3

const (
	maxBackoff = 8
	maxPoll    = 30 * time.Minute
)

// NextPoll is the wait before reading running checks again: the interval,
// growing by half each time nothing changed or the read failed (up to 8×,
// at most 30 min), doubled in the background (ci.ts nextPollMs).
func NextPoll(pollSeconds, unchanged int, focused bool) time.Duration {
	factor := 1.0
	for range max(0, unchanged) {
		factor *= 1.5
		if factor >= maxBackoff {
			factor = maxBackoff
			break
		}
	}
	d := time.Duration(float64(pollSeconds) * float64(time.Second) * factor)
	if !focused {
		d *= 2
	}
	return min(maxPoll, d.Round(time.Millisecond))
}

// PollDelay is when to read again, or false to wait for a refresh (ci.ts
// pollDelay).
func PollDelay(pollSeconds int, pending bool, unchanged, errors int, focused, background bool) (time.Duration, bool) {
	if !pending || errors >= MaxPollErrors {
		return 0, false
	}
	if !focused && !background {
		return 0, false
	}
	return NextPoll(pollSeconds, unchanged+errors*2, focused), true
}

// MenuAction names an item of a pull request row's menu.
type MenuAction uint8

const (
	MenuOpen MenuAction = iota
	MenuCheckout
	MenuOpenOnGitHub
	MenuCopyLink
	MenuCopyNumber
	MenuSeparator
	MenuReview
	MenuAddress
)

// MenuEntry is an item of a pull request row's menu.
type MenuEntry struct {
	Label  string
	Action MenuAction
}

// PullRequestMenu is the right-click menu of a row of the list
// (lib/prMenu.ts pullRequestMenu).
func PullRequestMenu(number int, state string) []MenuEntry {
	out := []MenuEntry{{Label: "Open #" + strconv.Itoa(number), Action: MenuOpen}, {Action: MenuSeparator},
		{Label: "✦ Review with Agent", Action: MenuReview}, {Label: "✦ Address Review Comments", Action: MenuAddress}, {Action: MenuSeparator}}
	if state == "OPEN" {
		out = append(out, MenuEntry{Label: "Check Out", Action: MenuCheckout})
	}
	return append(out,
		MenuEntry{Label: "Open on GitHub", Action: MenuOpenOnGitHub},
		MenuEntry{Action: MenuSeparator},
		MenuEntry{Label: "Copy Link", Action: MenuCopyLink},
		MenuEntry{Label: "Copy Number", Action: MenuCopyNumber},
	)
}

// PathLink is a file reference in a line of text (lib/pathLinks.ts).
type PathLink struct {
	Start, End   int // byte offsets in the line
	Path         string
	Line, Column int // 0 when absent
}

// pathRE is pathLinks.ts PATH_RE: paths like src/app.ts:42:7, ./main.go:10,
// /abs/file.sql or internal/db/store.go; a path needs a slash or an
// extension so plain words never become links.
var (
	pathRE    = regexp.MustCompile(`(?:^|[\s'"` + "`" + `(\[<])((?:\.{0,2}/)?(?:[\w@.+-]+/)*[\w@+-][\w@.+-]*\.[A-Za-z0-9]{1,10}|(?:\.{0,2}/)?(?:[\w@.+-]+/)+[\w@.+-]+)(?::(\d+))?(?::(\d+))?`)
	versionRE = regexp.MustCompile(`^v?\d+(\.\d+)+$`)
	trailRE   = regexp.MustCompile(`[.,:;]+$`)
)

// FindPathLinks finds file-path references (optionally with :line[:col])
// in a line (pathLinks.ts findPathLinks).
func FindPathLinks(text string) []PathLink {
	var out []PathLink
	for _, m := range pathRE.FindAllStringSubmatchIndex(text, -1) {
		path := text[m[2]:m[3]]
		if versionRE.MatchString(path) || strings.Contains(path, "://") {
			continue
		}
		l := PathLink{Start: m[2], End: m[1], Path: trailRE.ReplaceAllString(path, "")}
		if m[4] >= 0 {
			l.Line, _ = strconv.Atoi(text[m[4]:m[5]])
		}
		if m[6] >= 0 {
			l.Column, _ = strconv.Atoi(text[m[6]:m[7]])
		}
		out = append(out, l)
	}
	return out
}

// ResolvePath resolves a link path against the project root (pathLinks.ts
// resolvePath).
func ResolvePath(root, path string) string {
	if strings.HasPrefix(path, "/") {
		return path
	}
	var out []string
	for _, p := range strings.Split(root+"/"+path, "/") {
		switch p {
		case "", ".":
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, p)
		}
	}
	return "/" + strings.Join(out, "/")
}
