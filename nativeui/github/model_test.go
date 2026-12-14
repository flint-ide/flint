package github

import (
	"reflect"
	"testing"
	"time"

	gh "flint/internal/github"
)

func TestRollupAndSummary(t *testing.T) {
	checks := []gh.Check{{State: "success"}, {State: "failure"}, {State: "pending"}, {State: "skipped"}, {State: "weird"}}
	n := CountChecks(checks)
	if n != (gh.CheckCounts{Success: 1, Failure: 1, Pending: 1, Skipped: 1, Neutral: 1}) {
		t.Fatalf("counts %+v", n)
	}
	if RollupOf(n) != RollupFailure || ChecksSummary(n) != "1 failing, 1 pending, 1 successful, 1 skipped, 1 neutral" {
		t.Errorf("%s %q", RollupOf(n), ChecksSummary(n))
	}
	for _, tt := range []struct {
		n    gh.CheckCounts
		want Rollup
	}{
		{gh.CheckCounts{Pending: 1, Success: 1}, RollupPending},
		{gh.CheckCounts{Skipped: 1}, RollupSuccess},
		{gh.CheckCounts{}, RollupNone},
	} {
		if got := RollupOf(tt.n); got != tt.want {
			t.Errorf("%+v → %s", tt.n, got)
		}
	}
	if ChecksSummary(gh.CheckCounts{}) != "No checks" {
		t.Error("empty summary")
	}
	if CIStateOf(&gh.BranchChecks{Counts: gh.CheckCounts{Failure: 1}}) != RollupNone {
		t.Error("no pull request is none")
	}
	if RollupFailure.Glyph() != "✗" || RollupNone.Glyph() != "" || CheckGlyph("cancelled") != "–" {
		t.Error("glyphs")
	}
	if CheckStatusText(gh.Check{Status: "IN_PROGRESS"}) != "in progress" || CheckName(gh.Check{Name: "t", Workflow: "CI"}) != "CI / t" {
		t.Error("check texts")
	}
}

func TestCITransition(t *testing.T) {
	for _, tt := range []struct {
		prev, next Rollup
		want       string
	}{
		{"", RollupFailure, ""},
		{RollupPending, RollupFailure, "failed"},
		{RollupFailure, RollupFailure, ""},
		{RollupPending, RollupSuccess, "passed"},
		{RollupNone, RollupSuccess, ""},
	} {
		if got := CITransition(tt.prev, tt.next); got != tt.want {
			t.Errorf("%s→%s = %q", tt.prev, tt.next, got)
		}
	}
}

func TestPolling(t *testing.T) {
	if d := NextPoll(30, 0, true); d != 30*time.Second {
		t.Errorf("first %v", d)
	}
	if d := NextPoll(30, 1, true); d != 45*time.Second {
		t.Errorf("unchanged once %v", d)
	}
	if d := NextPoll(30, 50, true); d != 240*time.Second {
		t.Errorf("capped %v", d)
	}
	if d := NextPoll(600, 50, false); d != 30*time.Minute {
		t.Errorf("max %v", d)
	}
	if _, ok := PollDelay(30, false, 0, 0, true, false); ok {
		t.Error("polls with nothing pending")
	}
	if _, ok := PollDelay(30, true, 0, MaxPollErrors, true, false); ok {
		t.Error("polls after too many errors")
	}
	if _, ok := PollDelay(30, true, 0, 0, false, false); ok {
		t.Error("polls in the background without notifications")
	}
	if d, ok := PollDelay(30, true, 0, 1, true, false); !ok || d != NextPoll(30, 2, true) {
		t.Errorf("errors count twice: %v", d)
	}
}

func TestBadges(t *testing.T) {
	for _, tt := range []struct {
		state, decision string
		draft           bool
		want            Badge
		ok              bool
	}{
		{"MERGED", "APPROVED", false, Badge{"Merged", ToneMerged}, true},
		{"CLOSED", "", false, Badge{"Closed", ToneBad}, true},
		{"OPEN", "APPROVED", true, Badge{"Draft", ToneMuted}, true},
		{"OPEN", "CHANGES_REQUESTED", false, Badge{"Changes requested", ToneBad}, true},
		{"OPEN", "REVIEW_REQUIRED", false, Badge{"Review required", TonePending}, true},
		{"OPEN", "", false, Badge{}, false},
	} {
		got, ok := StateBadge(tt.state, tt.draft, tt.decision)
		if got != tt.want || ok != tt.ok {
			t.Errorf("%s %s %v → %+v %v", tt.state, tt.decision, tt.draft, got, ok)
		}
	}
	if ReviewStateLabel("CHANGES_REQUESTED") != "requested changes" || ReviewStateLabel("COMMENTED") != "commented" {
		t.Error("review labels")
	}
}

func TestTimeAgo(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	for iso, want := range map[string]string{
		"2026-12-14T11:59:30Z": "just now",
		"2026-12-14T11:55:00Z": "5m ago",
		"2026-12-14T09:00:00Z": "3h ago",
		"2026-12-12T12:00:00Z": "2d ago",
		"2026-01-02T12:00:00Z": "2026-01-02",
		"nonsense":             "",
	} {
		if got := TimeAgo(iso, now); got != want {
			t.Errorf("%s → %q, want %q", iso, got, want)
		}
	}
}

func TestSearchPullRequests(t *testing.T) {
	items := []gh.PullRequest{{Number: 12, Title: "Fix the Parser"}, {Number: 3, Title: "parser docs"}, {Number: 120, Title: "Other"}}
	nums := func(q string) []int {
		var out []int
		for _, p := range SearchPullRequests(items, q) {
			out = append(out, p.Number)
		}
		return out
	}
	for q, want := range map[string][]int{
		"":           {12, 3, 120},
		"parser":     {12, 3},
		"#12":        {12, 120},
		"12":         {12, 120},
		"parser fix": {12},
		"#3 docs":    {3},
		"nothing":    nil,
	} {
		if got := nums(q); !reflect.DeepEqual(got, want) {
			t.Errorf("%q → %v, want %v", q, got, want)
		}
	}
}

func TestPlaceThreads(t *testing.T) {
	threads := []gh.Thread{
		{ID: "a", Line: 5, Side: "RIGHT"},
		{ID: "b", Line: 2, Side: "LEFT"},
		{ID: "c", Line: 5, Side: "RIGHT"},
		{ID: "d", Line: 0, Side: "RIGHT"},
		{ID: "e", Line: 3, Side: "RIGHT", FileLevel: true},
		{ID: "f", Line: 99, Side: "RIGHT"},
	}
	anchors, detached := PlaceThreads(threads, 10, 10)
	want := []Anchor{{Side: "LEFT", Line: 2, ThreadIDs: []string{"b"}}, {Side: "RIGHT", Line: 5, ThreadIDs: []string{"a", "c"}}}
	if !reflect.DeepEqual(anchors, want) || !reflect.DeepEqual(detached, []string{"d", "e", "f"}) {
		t.Errorf("anchors %+v detached %v", anchors, detached)
	}
	if DetachedLabel(gh.Thread{FileLevel: true}) != "File" || DetachedLabel(gh.Thread{Side: "LEFT", OriginalLine: 9}) != "Outdated · base line 9" ||
		DetachedLabel(gh.Thread{Side: "RIGHT"}) != "Outdated · head line ?" {
		t.Error("detached labels")
	}
	if !IsCommentable([]gh.LineRange{{From: 3, To: 7}}, 7) || IsCommentable([]gh.LineRange{{From: 3, To: 7}}, 8) || IsCommentable(nil, 1) {
		t.Error("commentable")
	}
	tc := ThreadCounts([]gh.Thread{{Path: "a", Resolved: true}, {Path: "a"}, {Path: "b", Resolved: true}})
	if tc["a"] != (ThreadCount{1, 1}) || tc["b"] != (ThreadCount{0, 1}) {
		t.Errorf("counts %+v", tc)
	}
}

func TestTexts(t *testing.T) {
	if SubmitToast("APPROVE", 7) != "Approved #7" || SubmitToast("REQUEST_CHANGES", 7) != "Requested changes on #7" || SubmitToast("COMMENT", 7) != "Review submitted on #7" {
		t.Error("submit toasts")
	}
	if DiscardQuestion(1) != "Discard your pending review and its comment?" || DiscardQuestion(3) != "Discard your pending review and its 3 comments?" {
		t.Error("discard question")
	}
	if !IsSignInError("Not signed in to GitHub: sign in") || IsSignInError("") {
		t.Error("sign-in error")
	}
	if !IsWebURL("HTTPS://x") || IsWebURL("file:///etc") || IsWebURL("javascript:x") {
		t.Error("web urls")
	}
	if HeadLabel(gh.Details{HeadRef: "b", HeadOwner: "o", CrossRepository: true}) != "o:b" || HeadLabel(gh.Details{HeadRef: "b", HeadOwner: "o"}) != "b" {
		t.Error("head label")
	}
	if StatusLetter("removed") != "D" || StatusLetter("weird") != "M" || StatusColorVar("added") != "--ok" || StatusColorVar("renamed") != "--fg" || StatusColorVar("changed") != "--info" {
		t.Error("status letters")
	}
	if Plural(1, "commit") != "1 commit" || Plural(2, "commit") != "2 commits" || ShortOID("0123456789") != "0123456" {
		t.Error("plural / oid")
	}
	m := PullRequestMenu(5, "MERGED")
	for _, e := range m {
		if e.Action == MenuCheckout {
			t.Error("check out offered for a merged pull request")
		}
	}
}

func TestFindPathLinks(t *testing.T) {
	got := FindPathLinks("FAIL src/app.ts:42:7 at ./main.go:10, see v1.2.3 and https://x.io/a.go or (internal/db/store.go).")
	want := []PathLink{
		{Start: 5, End: 20, Path: "src/app.ts", Line: 42, Column: 7},
		{Start: 24, End: 36, Path: "./main.go", Line: 10},
		{Start: 75, End: 95, Path: "internal/db/store.go"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("links %+v", got)
	}
	if ResolvePath("/p", "./a/../b.go") != "/p/b.go" || ResolvePath("/p", "/abs.go") != "/abs.go" {
		t.Error("resolve")
	}
}

func TestLogLinesExpandsTabs(t *testing.T) {
	got := logLines("ok\tpkg\t0.4s\nplain")
	if got[0] != "ok      pkg     0.4s" || got[1] != "plain" {
		t.Fatalf("logLines = %q", got)
	}
}
