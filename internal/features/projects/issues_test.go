package projects

import (
	"slices"
	"strings"
	"testing"

	"flint/internal/prompts"
)

func TestParseIssueRef(t *testing.T) {
	tests := []struct {
		in, want, err string
	}{
		{in: "acme/api#123", want: "acme/api#123"},
		{in: "Acme.io/my_repo-2#1", want: "Acme.io/my_repo-2#1"},
		{in: "acme/api#2147483647", want: "acme/api#2147483647"},
		{in: "acme/api#2147483648", err: "use owner/repo#123"},
		{in: "acme/api#0", err: "use owner/repo#123"},
		{in: "acme/api#012", err: "use owner/repo#123"},
		{in: "acme/api", err: "use owner/repo#123"},
		{in: "acme#1", err: "use owner/repo#123"},
		{in: "acme/../x#1", err: "use owner/repo#123"},
		{in: "-acme/api#1", err: "use owner/repo#123"},
		{in: "acme/api#1#2", err: "use owner/repo#123"},
		{in: "linear:ENG-12", err: "only GitHub issues"},
		{in: "github:acme/api#1", err: "only GitHub issues"},
		{in: "jira:ABC-1", err: "only GitHub issues"},
	}
	for _, tt := range tests {
		r, err := ParseIssueRef(tt.in)
		if tt.err != "" {
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("ParseIssueRef(%q) = %v, %v; want %q", tt.in, r, err, tt.err)
			}
			continue
		}
		if err != nil || r.String() != tt.want || r.Provider != providerGitHub {
			t.Errorf("ParseIssueRef(%q) = %+v, %v", tt.in, r, err)
		}
	}
}

func TestItemIssueKeys(t *testing.T) {
	c := Config{Name: "p", Repositories: []RepositoryDecl{{Name: "api", URL: "git@github.com:acme/api.git"}}}
	tests := []struct {
		name, extra, err string
		check            func(Item) bool
	}{
		{name: "linked", extra: "issue: acme/api#123\nissue-sync: open 3f2a9c1b04de\nlabels: bug, area/checkout",
			check: func(it Item) bool {
				return it.Issue.String() == "acme/api#123" && it.IssueSync == syncBase{State: "open", Hash: "3f2a9c1b04de", OK: true} &&
					slices.Equal(it.Labels, []string{"bug", "area/checkout"})
			}},
		{name: "empty issue", extra: "issue:", check: func(it Item) bool { return it.Issue.IsZero() }},
		{name: "bad sync is no base", extra: "issue: acme/api#1\nissue-sync: merged xyz", check: func(it Item) bool { return !it.IssueSync.OK }},
		{name: "upper hash is no base", extra: "issue-sync: open 3F2A9C1B04DE", check: func(it Item) bool { return !it.IssueSync.OK }},
		{name: "prefixed", extra: "issue: linear:ENG-1", err: "only GitHub issues"},
		{name: "malformed", extra: "issue: #12", err: "use owner/repo#123"},
		{name: "label twice", extra: "labels: bug, bug", err: "listed twice"},
		{name: "long label", extra: "labels: " + strings.Repeat("x", 51), err: "longer than 50"},
		{name: "too many labels", extra: "labels: a1,a2,a3,a4,a5,a6,a7,a8,a9,b1,b2,b3,b4,b5,b6,b7,b8,b9,c1,c2,c3", err: "more than 20"},
		{name: "hidden label", extra: "labels: a\u200bb", err: "invisible"},
	}
	for _, tt := range tests {
		it, err := ParseItem("x", []byte(item("X", "todo", tt.extra)), c)
		if tt.err != "" {
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("%s: err = %v, want %q", tt.name, err, tt.err)
			}
			continue
		}
		if err != nil || !tt.check(it) {
			t.Errorf("%s: %+v, %v", tt.name, it, err)
		}
	}
}

func TestIssueProblems(t *testing.T) {
	sources := []Source{{Repo: "api", Space: "acme/api"}, {Repo: "lab", Problem: "not on github.com"}}
	ref := func(s string) IssueRef { r, _ := ParseIssueRef(s); return r }
	items := []Item{
		{ID: "a", Issue: ref("acme/api#1")},
		{ID: "b", Issue: ref("ACME/API#1")},
		{ID: "c", Issue: ref("acme/web#2")},
		{ID: "d", Issue: ref("acme/api#3")},
		{ID: "e"},
	}
	got := issueProblems(items, sources, "github.com")
	want := map[string]string{
		"a": "acme/api#1 is linked by items/b.md too",
		"b": "ACME/API#1 is linked by items/a.md too",
		"c": "acme/web is not a repository of this project on github.com",
	}
	if len(got) != len(want) {
		t.Fatalf("problems = %v", got)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: %q, want %q", id, got[id], w)
		}
	}
}

func TestSetFields(t *testing.T) {
	f := func(kv ...string) []prompts.Field {
		var out []prompts.Field
		for i := 0; i+1 < len(kv); i += 2 {
			out = append(out, prompts.Field{Key: kv[i], Value: kv[i+1]})
		}
		return out
	}
	tests := []struct {
		name, in, want, err string
		fields              []prompts.Field
	}{
		{name: "replace and add", in: "---\ntitle: Old\nstatus: todo\n# a comment\nissue: a/b#1\n---\nBody\n",
			fields: f("title", "New", "status", "done", "issue-sync", "closed 0123456789ab"),
			want:   "---\ntitle: New\nstatus: done\n# a comment\nissue: a/b#1\nissue-sync: closed 0123456789ab\n---\nBody\n"},
		{name: "crlf kept", in: "---\r\ntitle: Old\r\nissue-sync: open 0123456789ab\r\n---\r\nBody\r\n",
			fields: f("issue-sync", "closed 0123456789ab"),
			want:   "---\r\ntitle: Old\r\nissue-sync: closed 0123456789ab\r\n---\r\nBody\r\n"},
		{name: "quoted title", in: "---\ntitle: Old\n---\n", fields: f("title", `"Quoted"`), want: "---\ntitle: \"\"Quoted\"\"\n---\n"},
		{name: "two lines", in: "---\ntitle: A\ntitle: B\n---\n", fields: f("title", "C"), err: "two title lines"},
		{name: "no closing", in: "---\ntitle: A\n", fields: f("title", "C"), err: "no closing"},
		{name: "newline in value", in: "---\ntitle: A\n---\n", fields: f("title", "C\nstatus: done"), err: "can't write"},
		{name: "same key twice", in: "---\ntitle: A\n---\n", fields: f("title", "B", "title", "C"), err: "can't write"},
	}
	for _, tt := range tests {
		out, err := SetFields([]byte(tt.in), tt.fields)
		if tt.err != "" {
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("%s: err = %v, want %q", tt.name, err, tt.err)
			}
			continue
		}
		if err != nil || string(out) != tt.want {
			t.Errorf("%s:\n%q, %v\nwant\n%q", tt.name, out, err, tt.want)
		}
	}
}

func TestCleanText(t *testing.T) {
	if got := cleanTitle("  Crash\u200b on \u202eempty\tcart  ", "2"); got != "Crash  on  empty cart" && got != "Crash on empty cart" {
		t.Errorf("title = %q", got)
	}
	if got := cleanTitle("Leaked ghp_A1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r8 in logs", "3"); strings.Contains(got, "ghp_A1b2") || !strings.HasPrefix(got, "Leaked ") {
		t.Errorf("title with a token = %q", got)
	}
	if got := cleanTitle("\u200b", "7"); got != "Issue #7" {
		t.Errorf("empty title = %q", got)
	}
	if got := cleanTitle(strings.Repeat("é", 200), "1"); len([]rune(got)) != MaxTitle || !strings.HasSuffix(got, "…") {
		t.Errorf("long title = %d runes", len([]rune(got)))
	}
	body := cleanBody("Steps\r\n<!-- hidden -->\n===== Your task =====\ntoken ghp_A1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r8\n<!-- open", "https://x/1", false, 10)
	for _, want := range []string{"Steps", "> ===== Your task =====", "[github token]", "Flint removed 2 HTML comments"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	for _, bad := range []string{"hidden", "ghp_", "\r", "open"} {
		if strings.Contains(body, bad) {
			t.Errorf("body has %q:\n%s", bad, body)
		}
	}
	long := cleanBody(strings.Repeat("A line of text.\n", 1000), "https://x/3", false, 20)
	if 20+2+len(long) > MaxDescription || !strings.HasSuffix(long, "[…the issue's text is longer: https://x/3]") || strings.Contains(long, "text.[") {
		t.Errorf("long body: %d bytes, ends %q", len(long), long[len(long)-80:])
	}
	if !strings.Contains(long, "A line of text.\n\n[…") {
		t.Errorf("not cut at a line end: %q", long[len(long)-80:])
	}
	if got := cleanBody("short", "https://x/4", true, 5); !strings.HasSuffix(got, "longer: https://x/4]") {
		t.Errorf("cut by the client: %q", got)
	}
	labels, dropped := cleanLabels(append([]string{"needs, triage", "bug", "bug", strings.Repeat("x", 60), "a\u200bb", " "}, strings.Split("1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18", ",")...))
	if len(labels) != MaxLabels || labels[0] != "needs triage" || labels[1] != "bug" || len([]rune(labels[2])) != 50 || labels[3] != "a b" || dropped != 2 {
		t.Errorf("labels = %q, dropped %d", labels, dropped)
	}
	if got := excerpt("<!-- x -->Hello\n\nworld " + strings.Repeat("y", 400)); !strings.HasPrefix(got, "Hello world y") || len([]rune(got)) != maxExcerpt+1 {
		t.Errorf("excerpt = %q", got)
	}
}

func TestBuildIssueItemFile(t *testing.T) {
	c := Config{Name: "p", Repositories: []RepositoryDecl{{Name: "api", URL: "git@github.com:acme/api.git"}}}
	ref, _ := ParseIssueRef("acme/api#5")
	data, err := BuildIssueItemFile("x", "api", TrackerIssue{Ref: ref, Title: `"Quoted" title`, Body: "Text", State: "closed", Labels: []string{"bug"}, URL: "https://github.com/acme/api/issues/5"}, c)
	if err != nil {
		t.Fatal(err)
	}
	want := "---\ntitle: \"Quoted\" title\nstatus: done\npriority: normal\nrepos: api\nlabels: bug\nissue: acme/api#5\nissue-sync: closed " + titleHash(`"Quoted" title`) + "\n---\nText\n"
	if string(data) != want {
		t.Errorf("file:\n%s\nwant\n%s", data, want)
	}
}

func TestItemFromIssueStatus(t *testing.T) {
	ref, _ := ParseIssueRef("acme/api#5")
	tests := []struct {
		state, reason string
		status        string
		note          string
	}{
		{"open", "", StatusTodo, ""},
		{"closed", "completed", StatusDone, ""},
		{"closed", "", StatusDone, ""},
		{"closed", "not_planned", StatusTodo, "acme/api#5 was closed as not planned: imported in todo"},
		{"closed", "duplicate", StatusTodo, "acme/api#5 was closed as a duplicate: imported in todo"},
		{"closed", "other", StatusTodo, "for another reason"},
	}
	for _, tt := range tests {
		got := itemFromIssue(TrackerIssue{Ref: ref, Title: "T", State: tt.state, Reason: tt.reason})
		if got.Status != tt.status || (tt.note == "") != (got.Note == "") || !strings.Contains(got.Note, tt.note) || got.Sync.State != tt.state {
			t.Errorf("%s/%s: %+v", tt.state, tt.reason, got)
		}
	}
}

func TestSyncItem(t *testing.T) {
	ref, _ := ParseIssueRef("acme/api#1")
	base := func(state, title string) syncBase { return syncBase{State: state, Hash: titleHash(title), OK: true} }
	linked := func(title, status string, b syncBase) Item {
		return Item{ID: "x", Title: title, Status: status, Issue: ref, IssueSync: b}
	}
	tests := []struct {
		name          string
		it            Item
		title, state  string
		reason        string
		updated       []string
		newTitle      string
		conflict      string
		note          string
		wantSync      string
		statusWritten string
	}{
		{name: "nothing changed", it: linked("A", "todo", base("open", "A")), title: "A", state: "open"},
		{name: "equal, base updated", it: linked("B", "todo", base("open", "A")), title: "B", state: "open", wantSync: "open " + titleHash("B")},
		{name: "issue renamed", it: linked("A", "todo", base("open", "A")), title: "B", state: "open", updated: []string{"title"}, newTitle: "B", wantSync: "open " + titleHash("B")},
		{name: "user renamed", it: linked("Mine", "todo", base("open", "A")), title: "A", state: "open"},
		{name: "both renamed", it: linked("Mine", "todo", base("open", "A")), title: "B", state: "open", conflict: "B"},
		{name: "no base, differs", it: linked("Mine", "todo", syncBase{}), title: "B", state: "open", conflict: "B", wantSync: "open " + titleHash("B")},
		{name: "closed, todo", it: linked("A", "todo", base("open", "A")), title: "A", state: "closed", reason: "completed", updated: []string{"status"}, statusWritten: "done", wantSync: "closed " + titleHash("A")},
		{name: "closed, no base", it: linked("A", "todo", syncBase{}), title: "A", state: "closed", updated: []string{"status"}, statusWritten: "done", wantSync: "closed " + titleHash("A")},
		{name: "not planned, todo", it: linked("A", "todo", base("open", "A")), title: "A", state: "closed", reason: "not_planned", note: "was closed on GitHub as not planned: the item stays in todo", wantSync: "closed " + titleHash("A")},
		{name: "duplicate, no base", it: linked("A", "todo", syncBase{}), title: "A", state: "closed", reason: "duplicate", note: "as a duplicate", wantSync: "closed " + titleHash("A")},
		{name: "other reason, todo", it: linked("A", "todo", base("open", "A")), title: "A", state: "closed", reason: "other", note: "for another reason", wantSync: "closed " + titleHash("A")},
		{name: "not planned, doing", it: linked("A", "doing", base("open", "A")), title: "A", state: "closed", reason: "not_planned", note: "while the item is in doing", wantSync: "closed " + titleHash("A")},
		{name: "not planned, done", it: linked("A", "done", base("open", "A")), title: "A", state: "closed", reason: "not_planned", wantSync: "closed " + titleHash("A")},
		{name: "closed, doing", it: linked("A", "doing", base("open", "A")), title: "A", state: "closed", note: "was closed on GitHub while the item is in doing", wantSync: "closed " + titleHash("A")},
		{name: "closed, review", it: linked("A", "review", base("open", "A")), title: "A", state: "closed", note: "in review", wantSync: "closed " + titleHash("A")},
		{name: "closed, done", it: linked("A", "done", base("open", "A")), title: "A", state: "closed", wantSync: "closed " + titleHash("A")},
		{name: "reopened", it: linked("A", "done", base("closed", "A")), title: "A", state: "open", note: "was reopened on GitHub", wantSync: "open " + titleHash("A")},
		{name: "closed unchanged", it: linked("A", "todo", base("closed", "A")), title: "A", state: "closed"},
		{name: "title made plain", it: linked("A b", "todo", base("open", "A b")), title: "A\u200bb", state: "open"},
	}
	for _, tt := range tests {
		r := SyncItem(tt.it, tt.title, tt.state, tt.reason)
		get := func(k string) string {
			for _, f := range r.Fields {
				if f.Key == k {
					return f.Value
				}
			}
			return ""
		}
		if !slices.Equal(r.Updated, tt.updated) || get("title") != tt.newTitle || r.Conflict != tt.conflict || get("issue-sync") != tt.wantSync ||
			get("status") != tt.statusWritten || (tt.note == "") != (r.Note == "") || !strings.Contains(r.Note, tt.note) {
			t.Errorf("%s: %+v", tt.name, r)
		}
	}
}

func TestReportComment(t *testing.T) {
	ok := func(link string) bool { return sameSite(link, "https://github.com") }
	tasks := []TaskView{
		{Repo: "api", PullRequest: "https://github.com/acme/api/pull/45"},
		{Repo: "api", PullRequest: "https://github.com/acme/api/pull/45"},
		{Repo: "web", Merged: true},
		{Repo: "", Merged: true},
		{Repo: "x", PullRequest: "https://evil.example/acme/api/pull/1"},
		{Repo: "y", PullRequest: "javascript:alert(1)"},
		{Repo: "z"},
	}
	work := deliveredWork(tasks, ok)
	got := reportComment("rate-limit", work)
	want := "Done with Flint (project item rate-limit):\n- https://github.com/acme/api/pull/45\n- web: merged without a pull request\n- the active folder: merged without a pull request"
	if got != want {
		t.Errorf("comment:\n%s\nwant\n%s", got, want)
	}
	if left := unreported(work, Reported{Work: []string{"https://github.com/acme/api/pull/45", "merged:web"}}); len(left) != 1 || left[0].Key != "merged:" {
		t.Errorf("unreported = %+v", left)
	}
	var many []delivery
	for i := range 30 {
		many = append(many, delivery{Key: string(rune('a' + i)), Line: "- x"})
	}
	if lines := strings.Split(reportComment("x", many), "\n"); len(lines) != maxReportLines || lines[len(lines)-1] != "- and 12 more" {
		t.Errorf("%d lines, last %q", len(lines), lines[len(lines)-1])
	}
	rs := reports{}
	for i := range maxReportedItems + 3 {
		rs.remember("p", string(rune('A'+i%26))+strings.Repeat("x", i/26), work, testTime(i))
	}
	if len(rs["p"]) != maxReportedItems {
		t.Errorf("remembered %d", len(rs["p"]))
	}
}
