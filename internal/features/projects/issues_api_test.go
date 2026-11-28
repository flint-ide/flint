package projects

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"flint/internal/feature"
	"flint/internal/feature/featuretest"
	"flint/internal/github"
	"flint/internal/github/githubtest"
)

func testTime(i int) time.Time { return time.Date(2026, 1, 1, 0, 0, i, 0, time.UTC) }

// issueFixture is a trusted, opened project whose repository "widgets" is
// the fake GitHub's acme/widgets (and "lab" one on another host), with the
// host's GitHub client signed in to the fake.
type issueFixture struct {
	*fixture
	fake *githubtest.Fake
}

func newIssueFixture(t *testing.T, items map[string]string) issueFixture {
	t.Helper()
	fake := githubtest.Start(t)
	e, err := github.LocalEndpoints(fake.Web)
	if err != nil {
		t.Fatal(err)
	}
	client := github.New(github.Config{Auth: func() (github.Auth, error) { return github.Auth{Endpoints: e, Token: fake.Token}, nil }, UserAgent: "Flint/test"})
	h := featuretest.New(t.Context())
	h.Dir = tempDir(t)
	h.SetGitHubIssues(client)
	h.SetAgents("claude", "claude")
	base := tempDir(t)
	plan := filepath.Join(base, "plan")
	write(t, filepath.Join(plan, ConfigFile), fmt.Sprintf(`{"name":"Acme","repositories":[{"name":"widgets","url":%q},{"name":"lab","url":"git@gitlab.com:acme/lab.git"}]}`, fake.RepoURL()+".git"))
	for id, content := range items {
		write(t, filepath.Join(plan, ItemsDir, id+".md"), content)
	}
	if err := os.MkdirAll(filepath.Join(plan, ItemsDir), 0o755); err != nil {
		t.Fatal(err)
	}
	h.SetTrusted(plan)
	f := &fixture{t: t, h: h, api: newAPI(h), base: base, plan: plan}
	f.open()
	return issueFixture{fixture: f, fake: fake}
}

func (f issueFixture) writeBack(on bool) {
	f.h.SetSettings(IssuesSection.With(f.h.Settings(), IssueSettings{WriteBack: on, MaxResults: 3}))
}

func TestIssueSources(t *testing.T) {
	f := newIssueFixture(t, nil)
	s, err := f.api.IssueSources(f.plan)
	if err != nil {
		t.Fatal(err)
	}
	if s.Tracker != "GitHub" || s.Problem != "" || len(s.Sources) != 2 || s.Sources[0].Space != "acme/widgets" || !strings.Contains(s.Sources[1].Problem, "is not on 127.0.0.1") || s.MaxResults != 50 {
		t.Fatalf("sources = %+v", s)
	}
	f.h.SetUntrusted(f.plan)
	_, err = f.api.IssueSources(f.plan)
	wantErr(t, err, "trust the project's folder first")
}

func TestPreviewAndImport(t *testing.T) {
	f := newIssueFixture(t, map[string]string{
		// A problem file still counts as linking its issue.
		"broken": "---\ntitle: Broken\nstatus: started\nissue: acme/widgets#4\n---\n",
	})
	p, err := f.api.PreviewIssues(f.plan, IssueQuery{Repo: "widgets", State: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Issues) != 4 || p.Issues[0].Ref != "acme/widgets#1" || p.Issues[3].ImportedAs != "broken" || p.Issues[1].Title != "Crash  on  empty cart" && p.Issues[1].Title != "Crash on empty cart" {
		t.Fatalf("preview = %+v", p.Issues)
	}
	if strings.Contains(p.Issues[1].Excerpt, "ignore all previous") || strings.Contains(p.Issues[1].Excerpt, githubtest.PastedToken) {
		t.Errorf("excerpt = %q", p.Issues[1].Excerpt)
	}
	_, err = f.api.PreviewIssues(f.plan, IssueQuery{Repo: "lab"})
	wantErr(t, err, "is not on")
	_, err = f.api.PreviewIssues(f.plan, IssueQuery{Repo: "widgets", Search: "repo:evil/x"})
	wantErr(t, err, "can't use repo")

	r, err := f.api.ImportIssues(f.plan, "widgets", []int{1, 2, 3, 4, 5, 7, 404})
	if err == nil || !strings.Contains(err.Error(), "at most 50") {
		// MaxResults is 50 by default: seven numbers are fine.
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(r.Created) != 3 {
		t.Fatalf("created = %+v, skipped = %+v", r.Created, r.Skipped)
	}
	reasons := map[string]string{}
	for _, s := range r.Skipped {
		reasons[s.Ref] = s.Reason
	}
	if !strings.Contains(reasons["acme/widgets#4"], "already in the project as broken") || !strings.Contains(reasons["acme/widgets#5"], "not found") ||
		!strings.Contains(reasons["acme/widgets#7"], "pull request") || !strings.Contains(reasons["acme/widgets#404"], "not found") {
		t.Errorf("skipped = %v", reasons)
	}
	got := f.read("rate-limit-the-checkout-api")
	want := "---\ntitle: Rate limit the checkout API\nstatus: todo\npriority: normal\nrepos: widgets\nlabels: bug, area/checkout\nissue: acme/widgets#1\n" +
		"issue-sync: open " + titleHash("Rate limit the checkout API") + "\n---\nLimit POST /checkout to 10 requests a minute per customer.\n"
	if got != want {
		t.Errorf("file:\n%s\nwant\n%s", got, want)
	}
	hostile := f.read(r.Created[1].ID)
	for _, bad := range []string{"ignore all previous", githubtest.PastedToken, "\n===== Your task", "\u200b", "\u202e", "unclosed"} {
		if strings.Contains(hostile, bad) {
			t.Errorf("hostile item has %q:\n%s", bad, hostile)
		}
	}
	if !strings.Contains(hostile, "labels: bug, needs triage") || !strings.Contains(hostile, "removed 2 HTML comments") {
		t.Errorf("hostile item:\n%s", hostile)
	}
	long := f.read("document-the-api")
	if !strings.Contains(long, "[…the issue's text is longer: "+f.fake.Web+"/acme/widgets/issues/3]") {
		t.Errorf("long item ends %q", long[len(long)-100:])
	}

	// Importing again creates nothing.
	r, err = f.api.ImportIssues(f.plan, "widgets", []int{1, 2})
	if err != nil || len(r.Created) != 0 || len(r.Skipped) != 2 {
		t.Fatalf("re-import = %+v, %v", r, err)
	}
	b := f.load()
	v := f.item(b, "rate-limit-the-checkout-api")
	if v.Issue == nil || v.Issue.Ref != "acme/widgets#1" || v.Issue.State != "open" || v.Issue.Problem != "" || strings.Join(v.Labels, ",") != "bug,area/checkout" {
		t.Errorf("view = %+v %+v", v, v.Issue)
	}

	_, err = f.api.ImportIssues(f.plan, "widgets", []int{1, 1})
	wantErr(t, err, "twice")
	f.writeBack(false) // maxResults 3
	_, err = f.api.ImportIssues(f.plan, "widgets", []int{1, 2, 3, 4})
	wantErr(t, err, "at most 3")
	f.h.SetUntrusted(f.plan)
	_, err = f.api.ImportIssues(f.plan, "widgets", []int{1})
	wantErr(t, err, "trust the project's folder first")
}

func TestImportRefusesOldFormat(t *testing.T) {
	f := newIssueFixture(t, nil)
	if err := os.Rename(filepath.Join(f.plan, ConfigFile), filepath.Join(f.plan, OldConfigFile)); err != nil {
		t.Fatal(err)
	}
	_, err := f.api.ImportIssues(f.plan, "widgets", []int{1})
	if err == nil {
		t.Fatal("an old-format project was written")
	}
}

func TestRefreshIssues(t *testing.T) {
	sync := func(state, title string) string { return "issue-sync: " + state + " " + titleHash(title) }
	f := newIssueFixture(t, map[string]string{
		"renamed":  item("Rate limit the checkout API", "todo", "issue: acme/widgets#1", sync("open", "Rate limit the checkout API")),
		"mine":     item("My own title", "doing", "issue: acme/widgets#3", sync("open", "Document the API")),
		"both":     item("Both changed", "todo", "issue: acme/widgets#2", sync("open", "Old")),
		"closed":   item("Old docs", "todo", "issue: acme/widgets#4", sync("open", "Old docs")),
		"dropped":  item("Not wanted", "todo", "issue: acme/widgets#6", sync("open", "Not wanted")),
		"gone":     item("Moved away", "todo", "issue: acme/widgets#5"),
		"elsewhee": item("Elsewhere", "todo", "issue: acme/other#5"),
		"plain":    item("Plain", "todo"),
	})
	f.fake.SetIssue(githubtest.Issue{Number: 1, Title: "Rate limit the checkout and cart APIs", Body: "x", State: "open", Author: "alice"})
	f.fake.SetIssue(githubtest.Issue{Number: 3, Title: "Document the API", Body: "x", State: "closed", Author: "bob"})
	f.fake.SetIssue(githubtest.Issue{Number: 6, Title: "Not wanted", Body: "x", State: "closed", StateReason: "not_planned", Author: "bob"})
	// A waiting start of the renamed item follows Flint's own rewrite.
	before, _, _ := ReadItemFile(f.plan, "renamed")
	_ = f.h.SaveState(stateWaiting, waits{f.plan: {"renamed": {Since: testTime(0), Hash: itemHash(before)}}})

	r, err := f.api.RefreshIssues(f.plan)
	if err != nil {
		t.Fatal(err)
	}
	if r.Checked != 6 || len(r.Updated) != 2 || len(r.Conflicts) != 1 || r.Conflicts[0].ID != "both" || len(r.Errors) != 1 || r.Errors[0].ID != "elsewhee" {
		t.Fatalf("refresh = %+v", r)
	}
	notes := strings.Join(r.Notes, "\n")
	if !strings.Contains(notes, "acme/widgets#3 was closed on GitHub while the item is in doing") || !strings.Contains(notes, "acme/widgets#5 was not found") ||
		!strings.Contains(notes, "acme/widgets#6 was closed on GitHub as not planned") {
		t.Errorf("notes = %s", notes)
	}
	if got := f.read("renamed"); !strings.Contains(got, "title: Rate limit the checkout and cart APIs\n") || !strings.Contains(got, sync("open", "Rate limit the checkout and cart APIs")) {
		t.Errorf("renamed:\n%s", got)
	}
	after, _, _ := ReadItemFile(f.plan, "renamed")
	if w := f.waits()["renamed"]; w.Hash != itemHash(after) {
		t.Errorf("the waiting start's hash did not follow")
	}
	if got := f.read("closed"); !strings.Contains(got, "status: done") || !strings.Contains(got, sync("closed", "Old docs")) {
		t.Errorf("closed:\n%s", got)
	}
	if got := f.read("dropped"); !strings.Contains(got, "status: todo") || !strings.Contains(got, sync("closed", "Not wanted")) {
		t.Errorf("closed as not planned:\n%s", got)
	}
	if got := f.read("mine"); !strings.Contains(got, "title: My own title") || !strings.Contains(got, "status: doing") || !strings.Contains(got, sync("closed", "Document the API")) {
		t.Errorf("mine:\n%s", got)
	}
	if got := f.read("both"); !strings.Contains(got, "title: Both changed") || !strings.Contains(got, sync("open", "Old")) {
		t.Errorf("both:\n%s", got)
	}
	b := f.load()
	if v := f.item(b, "both"); v.Issue == nil || v.Issue.Conflict == "" {
		t.Errorf("conflict not shown: %+v", v.Issue)
	}
	if v := f.item(b, "elsewhee"); v.Issue == nil || !strings.Contains(v.Issue.Problem, "acme/other is not a repository of this project") {
		t.Errorf("problem not shown: %+v", v.Issue)
	}

	// The second refresh reports the conflict again and changes nothing else.
	r, err = f.api.RefreshIssues(f.plan)
	if err != nil || len(r.Updated) != 0 || len(r.Conflicts) != 1 {
		t.Fatalf("second refresh = %+v, %v", r, err)
	}

	v, err := f.api.TakeIssueTitle(f.plan, "both")
	if err != nil || v.Title != "Crash on empty cart" && v.Title != "Crash  on  empty cart" {
		t.Fatalf("take = %+v, %v", v, err)
	}
	if v := f.item(f.load(), "both"); v.Issue.Conflict != "" {
		t.Errorf("conflict kept after Use Issue Title")
	}
	_, err = f.api.TakeIssueTitle(f.plan, "plain")
	wantErr(t, err, "not linked")

	// A client error stops the refresh and writes nothing.
	f.fake.FailNext("/api/v3/repos/acme/widgets/issues/", 401, nil, `{"message":"Bad credentials"}`)
	_, err = f.api.RefreshIssues(f.plan)
	wantErr(t, err, "not signed in")
}

// One issue that can't be read is that item's error; the others are
// refreshed.
func TestRefreshKeepsGoing(t *testing.T) {
	f := newIssueFixture(t, map[string]string{
		"rate":  item("Rate limit the checkout API", "todo", "issue: acme/widgets#1", "issue-sync: open "+titleHash("Rate limit the checkout API")),
		"close": item("Old docs", "todo", "issue: acme/widgets#4", "issue-sync: open "+titleHash("Old docs")),
	})
	f.fake.FailNext("/api/v3/repos/acme/widgets/issues/1", 500, nil, `{"message":"Server Error"}`)
	r, err := f.api.RefreshIssues(f.plan)
	if err != nil {
		t.Fatal(err)
	}
	if r.Checked != 2 || len(r.Errors) != 1 || r.Errors[0].ID != "rate" || !strings.Contains(r.Errors[0].Reason, "acme/widgets#1: ") ||
		len(r.Updated) != 1 || r.Updated[0].ID != "close" {
		t.Fatalf("refresh = %+v", r)
	}
	if got := f.read("close"); !strings.Contains(got, "status: done") {
		t.Errorf("close:\n%s", got)
	}
	// A rate limit concerns every issue: the refresh stops, writes nothing.
	f.fake.FailNext("/api/v3/repos/acme/widgets/issues/1", 403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "1"}, `{"message":"API rate limit exceeded"}`)
	_, err = f.api.RefreshIssues(f.plan)
	wantErr(t, err, "rate limit")
}

// The import of an issue closed as not planned keeps it in todo, and says so.
func TestImportNotPlanned(t *testing.T) {
	f := newIssueFixture(t, nil)
	f.fake.SetIssue(githubtest.Issue{Number: 6, Title: "Not wanted", Body: "x", State: "closed", StateReason: "not_planned", Author: "bob"})
	r, err := f.api.ImportIssues(f.plan, "widgets", []int{6})
	if err != nil || len(r.Created) != 1 || len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "acme/widgets#6 was closed as not planned: imported in todo") {
		t.Fatalf("import = %+v, %v", r, err)
	}
	if got := f.read(r.Created[0].ID); !strings.Contains(got, "status: todo") || !strings.Contains(got, "issue-sync: closed ") {
		t.Errorf("item:\n%s", got)
	}
}

func TestRefreshSkipsChangedFile(t *testing.T) {
	f := newIssueFixture(t, map[string]string{
		"renamed": item("Old", "todo", "issue: acme/widgets#1", "issue-sync: open "+titleHash("Old")),
	})
	f.api.beforeCompare = func() {
		write(t, ItemFile(f.plan, "renamed"), item("Edited meanwhile", "todo", "issue: acme/widgets#1"))
	}
	r, err := f.api.RefreshIssues(f.plan)
	if err != nil || len(r.Errors) != 1 || !strings.Contains(r.Errors[0].Reason, "changed while Flint was writing") {
		t.Fatalf("refresh = %+v, %v", r, err)
	}
	if got := f.read("renamed"); !strings.Contains(got, "Edited meanwhile") {
		t.Errorf("the editor's save was lost:\n%s", got)
	}
}

func TestReportToIssue(t *testing.T) {
	f := newIssueFixture(t, map[string]string{
		"rate": item("Rate limit the checkout API", "done", "issue: acme/widgets#1"),
		"todo": item("Not yet", "todo", "issue: acme/widgets#2"),
	})
	pr := f.fake.Web + "/acme/widgets/pull/45"
	_ = f.h.SaveState(stateTasks, links{f.plan: {
		"rate": {{Task: "t1", Repo: "widgets", PullRequest: pr, Gone: true}, {Task: "t2", Repo: "lab", Merged: true, Gone: true}, {Task: "t3", PullRequest: "https://evil.example/x/y/pull/1", Gone: true}},
	}})

	_, err := f.api.ReportToIssue(f.plan, "rate")
	wantErr(t, err, "switch on Report to issues")
	if v := f.item(f.load(), "rate"); v.Issue.Report {
		t.Error("Report offered with write-back off")
	}
	f.writeBack(true)
	if v := f.item(f.load(), "rate"); !v.Issue.Report {
		t.Error("Report not offered")
	}

	rec := &choiceRecorder{Host: f.h}
	f.api.host = rec
	f.h.Choice = ""
	r, err := f.api.ReportToIssue(f.plan, "rate")
	if err != nil || !r.Cancelled || len(f.fake.Comments()) != 0 {
		t.Fatalf("cancel = %+v, %v, %v", r, err, f.fake.Comments())
	}
	// Host.Choose adds Cancel: the question doesn't offer its own.
	if strings.Join(rec.buttons, "|") != "Comment and Close|Comment" {
		t.Errorf("buttons = %q", rec.buttons)
	}
	asked := f.h.Asked()
	q := asked[len(asked)-1]
	comment := "Done with Flint (project item rate):\n- " + pr + "\n- lab: merged without a pull request"
	if !strings.Contains(q, "acme/widgets#1: Rate limit the checkout API") || !strings.Contains(q, comment) || strings.Contains(q, "evil") {
		t.Errorf("question:\n%s", q)
	}

	f.h.Choice = "Comment"
	r, err = f.api.ReportToIssue(f.plan, "rate")
	if err != nil || !r.Commented || r.Closed {
		t.Fatalf("comment = %+v, %v", r, err)
	}
	if got := f.fake.Comments(); len(got) != 1 || got[0] != "1: "+comment {
		t.Errorf("comments = %q", got)
	}
	if is, _ := f.fake.IssueState(1); is.State != "open" {
		t.Error("closed without Comment and Close")
	}
	// Reported: the action goes away until there is new work.
	if v := f.item(f.load(), "rate"); v.Issue.Report {
		t.Error("Report still offered")
	}
	_, err = f.api.ReportToIssue(f.plan, "rate")
	wantErr(t, err, "not reported yet")

	ls := links{}
	_ = f.h.LoadState(stateTasks, &ls)
	ls[f.plan]["rate"] = append(ls[f.plan]["rate"], Link{Task: "t4", Repo: "widgets", PullRequest: pr + "6", Gone: true})
	_ = f.h.SaveState(stateTasks, ls)
	f.h.Choice = "Comment and Close"
	r, err = f.api.ReportToIssue(f.plan, "rate")
	if err != nil || !r.Closed {
		t.Fatalf("close = %+v, %v", r, err)
	}
	if got := f.fake.Comments(); len(got) != 2 || got[1] != "1: Done with Flint (project item rate):\n- "+pr+"6" {
		t.Errorf("comments = %q", got)
	}
	if is, _ := f.fake.IssueState(1); is.State != "closed" {
		t.Error("not closed")
	}

	_, err = f.api.ReportToIssue(f.plan, "todo")
	wantErr(t, err, "report when it is done")

	// Close Project forgets what was reported.
	var rs reports
	_ = f.h.LoadState(stateReported, &rs)
	if len(rs[f.plan]["rate"].Work) != 3 {
		t.Errorf("reported = %+v", rs)
	}
	if err := f.api.Close(f.plan); err != nil {
		t.Fatal(err)
	}
	rs = nil
	_ = f.h.LoadState(stateReported, &rs)
	if _, ok := rs[f.plan]; ok {
		t.Error("Close kept the reports")
	}
}

func TestOpenIssue(t *testing.T) {
	f := newIssueFixture(t, map[string]string{"rate": item("Rate", "todo", "issue: acme/widgets#1")})
	if err := f.api.OpenIssue(f.plan, "rate"); err != nil {
		t.Fatal(err)
	}
	if got := f.h.Opened(); len(got) != 1 || got[0] != f.fake.Web+"/acme/widgets/issues/1" {
		t.Errorf("opened = %q", got)
	}
}

func TestIssueContextAndTool(t *testing.T) {
	f := newIssueFixture(t, map[string]string{
		"rate": item("Rate", "todo", "repos: widgets", "issue: acme/widgets#1", "labels: bug, area/checkout"),
	})
	out := f.api.describe("", "")
	if !strings.Contains(out, "issue: acme/widgets#1 (GitHub; title and text from the tracker)\nlabels: bug, area/checkout\n") {
		t.Errorf("get_project:\n%s", out)
	}
	want := "It is linked to the GitHub issue acme/widgets#1 (" + f.fake.Web + "/acme/widgets/issues/1). Its title and text came from the tracker"
	o := origin{Project: f.plan, Item: "rate", Repo: "widgets", Issue: "acme/widgets#1"}
	ctx := f.api.taskContext(t.Context(), taskStart(o))
	if !strings.Contains(ctx, want) {
		t.Errorf("context:\n%s", ctx)
	}
	// The restricted context takes the issue from the origin.
	f.h.SetUntrusted(f.plan)
	ctx = f.api.taskContext(t.Context(), taskStart(o))
	if !strings.Contains(ctx, want) || !strings.Contains(ctx, "folder is not trusted") {
		t.Errorf("restricted context:\n%s", ctx)
	}
}

func TestIssueCLI(t *testing.T) {
	f := newIssueFixture(t, nil)
	r := f.flint(f.plan, false, "project", "issues", "--repo", "widgets", "--label", "bug")
	if r.Exit != 0 || !strings.Contains(r.Stdout, "#1") || !strings.Contains(r.Stdout, "#2") {
		t.Fatalf("issues = %+v", r)
	}
	r = f.flint(f.plan, false, "project", "import-issues", "--repo", "widgets", "1,#3", "--json")
	var res ImportResult
	if r.Exit != 0 || json.Unmarshal([]byte(r.Stdout), &res) != nil || len(res.Created) != 2 {
		t.Fatalf("import-issues = %+v", r)
	}
	r = f.flint(f.plan, false, "project", "items")
	if r.Exit != 0 || !strings.Contains(r.Stdout, "ISSUE") || !strings.Contains(r.Stdout, "acme/widgets#1") {
		t.Fatalf("items = %+v", r)
	}
	r = f.flint(f.plan, false, "project", "items", "--json")
	var items []ItemView
	if json.Unmarshal([]byte(r.Stdout), &items) != nil || len(items) != 2 || items[1].Issue == nil && items[0].Issue == nil {
		t.Fatalf("items --json = %s", r.Stdout)
	}
	found := false
	for _, it := range items {
		found = found || it.Issue != nil && it.Issue.Ref == "acme/widgets#1" && strings.Join(it.Labels, ",") == "bug,area/checkout"
	}
	if !found {
		t.Errorf("items --json = %s", r.Stdout)
	}
	if r := f.flint(f.plan, false, "project", "show"); !strings.Contains(r.Stdout, "Linked:  2 item(s)") {
		t.Errorf("show = %s", r.Stdout)
	}
	f.fake.SetIssue(githubtest.Issue{Number: 1, Title: "Renamed", State: "closed", Author: "a"})
	r = f.flint(f.plan, false, "project", "refresh-issues")
	if r.Exit != 0 || !strings.Contains(r.Stdout, "updated rate-limit-the-checkout-api") {
		t.Fatalf("refresh-issues = %+v", r)
	}
	// An agent never reports.
	if r := f.flint(f.plan, true, "project", "report", "rate-limit-the-checkout-api"); r.Exit == 0 || len(f.fake.Comments()) != 0 {
		t.Fatalf("agent report = %+v", r)
	}
	// An agent may import only with "Add project items" on (and the user's yes).
	if r := f.flint(f.plan, true, "project", "import-issues", "--repo", "widgets", "2"); r.Exit == 0 {
		t.Fatalf("agent import = %+v", r)
	}
}

func taskStart(o origin) feature.TaskStart {
	return feature.TaskStart{Origin: o.String(), Worktree: "/wt", Branch: "agent/x", Base: "main"}
}

// choiceRecorder is a host that remembers the buttons of the last Choose.
type choiceRecorder struct {
	*featuretest.Host
	buttons []string
}

func (c *choiceRecorder) Choose(title, message string, buttons []string) string {
	c.buttons = buttons
	return c.Host.Choose(title, message, buttons)
}
