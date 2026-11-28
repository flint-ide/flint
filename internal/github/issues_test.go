package github

import (
	"errors"
	"strings"
	"testing"

	"flint/internal/github/githubtest"
)

func TestSearchString(t *testing.T) {
	tests := []struct {
		name string
		q    IssueQuery
		want string
		err  string
	}{
		{name: "default is open", want: "repo:acme/widgets is:issue state:open"},
		{name: "all states", q: IssueQuery{State: "all"}, want: "repo:acme/widgets is:issue"},
		{name: "closed", q: IssueQuery{State: "closed"}, want: "repo:acme/widgets is:issue state:closed"},
		{name: "filters quoted", q: IssueQuery{Labels: []string{"bug", " area/checkout ", ""}, Milestone: "v1 beta", Assignee: "octocat", Search: "crash cart"},
			want: `repo:acme/widgets is:issue state:open label:"bug" label:"area/checkout" milestone:"v1 beta" assignee:octocat crash cart`},
		{name: "no assignee", q: IssueQuery{Assignee: "none"}, want: "repo:acme/widgets is:issue state:open no:assignee"},
		{name: "unknown state", q: IssueQuery{State: "merged"}, err: "state"},
		{name: "quote in label", q: IssueQuery{Labels: []string{`a" repo:evil/x "`}}, err: "quote"},
		{name: "control in milestone", q: IssueQuery{Milestone: "v1\nrepo:x/y"}, err: "control"},
		{name: "long label", q: IssueQuery{Labels: []string{strings.Repeat("a", 101)}}, err: "longer"},
		{name: "too many labels", q: IssueQuery{Labels: strings.Split("a,b,c,d,e,f,g,h,i,j,k", ",")}, err: "at most 10"},
		{name: "bad assignee", q: IssueQuery{Assignee: "a b"}, err: "assignee"},
		{name: "repo in search", q: IssueQuery{Search: "crash repo:evil/x"}, err: "repo"},
		{name: "negated org", q: IssueQuery{Search: "-org:evil"}, err: "org"},
		{name: "pull requests", q: IssueQuery{Search: "IS:PR"}, err: "is:pr"},
		{name: "user", q: IssueQuery{Search: "user:x"}, err: "user"},
		{name: "long search", q: IssueQuery{Search: strings.Repeat("a", 257)}, err: "longer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := SearchString("acme", "widgets", tt.q)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("err = %v, want %q", err, tt.err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
	if _, err := SearchString("acme", "../x", IssueQuery{}); err == nil {
		t.Fatal("a bad repository name was accepted")
	}
}

func TestRepoOnHost(t *testing.T) {
	tests := []struct {
		url, host   string
		owner, name string
		ok          bool
	}{
		{"https://github.com/acme/api.git", "github.com", "acme", "api", true},
		{"git@github.com:acme/api.git", "github.com", "acme", "api", true},
		{"ssh://git@ssh.github.com:443/acme/api", "github.com", "acme", "api", true},
		{"https://ghe.corp:8443/acme/api", "ghe.corp:8443", "acme", "api", true},
		{"git@ghe.corp:acme/api.git", "ghe.corp:8443", "acme", "api", true},
		{"https://acme.ghe.com/team/api", "acme.ghe.com", "team", "api", true},
		{"git@gitlab.com:acme/api.git", "github.com", "", "", false},
		{"https://github.com/acme", "github.com", "", "", false},
		{"https://github.com/acme/-x", "github.com", "", "", false},
	}
	for _, tt := range tests {
		o, n, ok := RepoOnHost(tt.url, tt.host)
		if o != tt.owner || n != tt.name || ok != tt.ok {
			t.Errorf("RepoOnHost(%q, %q) = %q, %q, %v", tt.url, tt.host, o, n, ok)
		}
	}
}

func TestSearchIssuesDropsForeignAndPulls(t *testing.T) {
	f := newFixture(t)
	page, err := f.c.SearchIssues(ctx(), githubtest.Owner, githubtest.Repo, IssueQuery{State: "all"}, 50)
	if err != nil {
		t.Fatal(err)
	}
	var nums []int
	for _, is := range page.Issues {
		nums = append(nums, is.Number)
		if is.Owner != githubtest.Owner || is.Repo != githubtest.Repo {
			t.Errorf("issue %d from %s/%s", is.Number, is.Owner, is.Repo)
		}
	}
	if len(nums) != 4 || nums[0] != githubtest.IssueRateLimit {
		t.Fatalf("issues = %v (pull requests, transferred and foreign ones must be dropped)", nums)
	}
	if q := f.fake.SearchQuery(); q != "repo:acme/widgets is:issue" {
		t.Errorf("q = %q", q)
	}
	r := f.fake.Requests()
	last := r[len(r)-1]
	if !strings.Contains(last.Query, "per_page=50") || !strings.Contains(last.Query, "sort=updated") {
		t.Errorf("query = %q", last.Query)
	}
	page, err = f.c.SearchIssues(ctx(), githubtest.Owner, githubtest.Repo, IssueQuery{Labels: []string{"bug"}, Assignee: "octocat"}, 10)
	if err != nil || len(page.Issues) != 1 || page.Issues[0].Number != githubtest.IssueRateLimit {
		t.Fatalf("filtered = %+v, %v", page, err)
	}
	want := f.fake.Web + "/acme/widgets/issues/1"
	if got := page.Issues[0]; got.URL != want || got.Author != "alice" || strings.Join(got.Labels, ",") != "bug,area/checkout" || got.State != "open" {
		t.Errorf("issue = %+v", got)
	}
}

func TestIssue(t *testing.T) {
	f := newFixture(t)
	tests := []struct {
		n   int
		err error
	}{
		{githubtest.IssueRateLimit, nil},
		{githubtest.IssueTransferred, ErrIssueNotFound},
		{404, ErrIssueNotFound},
		{7, ErrIsPullRequest},
	}
	for _, tt := range tests {
		is, err := f.c.Issue(ctx(), githubtest.Owner, githubtest.Repo, tt.n)
		if !errors.Is(err, tt.err) {
			t.Errorf("Issue(%d) err = %v, want %v", tt.n, err, tt.err)
		}
		if tt.err == nil && (is.Number != tt.n || is.Title != "Rate limit the checkout API") {
			t.Errorf("Issue(%d) = %+v", tt.n, is)
		}
	}
	// Asked again: conditional, answered 304, same issue.
	before := f.fake.NotModified()
	is, err := f.c.Issue(ctx(), githubtest.Owner, githubtest.Repo, githubtest.IssueRateLimit)
	if err != nil || is.Number != 1 || f.fake.NotModified() != before+1 {
		t.Fatalf("second read: %+v, %v, 304s %d→%d", is, err, before, f.fake.NotModified())
	}
	for _, bad := range []struct {
		owner, name string
		n           int
	}{{"..", "x", 1}, {"acme", "widgets", 0}, {"acme", "a/b", 1}} {
		if _, err := f.c.Issue(ctx(), bad.owner, bad.name, bad.n); err == nil {
			t.Errorf("Issue(%q, %q, %d) accepted", bad.owner, bad.name, bad.n)
		}
	}
}

func TestIssueStateReason(t *testing.T) {
	f := newFixture(t)
	tests := []struct {
		state, reason string
		want          string
	}{
		{"open", "", ""},
		{"open", "reopened", ""},
		{"closed", "completed", "completed"},
		{"closed", "", ""},
		{"closed", "not_planned", "not_planned"},
		{"closed", "NOT_PLANNED", "not_planned"},
		{"closed", "duplicate", "duplicate"},
		{"closed", "reopened", ""},
		{"closed", "<b>spam</b>", "other"},
	}
	for i, tt := range tests {
		n := 60 + i
		f.fake.SetIssue(githubtest.Issue{Number: n, Title: "R", State: tt.state, StateReason: tt.reason, Author: "x"})
		is, err := f.c.Issue(ctx(), githubtest.Owner, githubtest.Repo, n)
		if err != nil || is.StateReason != tt.want {
			t.Errorf("%s/%q: reason %q, %v; want %q", tt.state, tt.reason, is.StateReason, err, tt.want)
		}
	}
}

func TestIssueBodyCut(t *testing.T) {
	f := newFixture(t)
	f.fake.SetIssue(githubtest.Issue{Number: 50, Title: "Big", Body: strings.Repeat("é", MaxIssueBody), State: "open", Author: "x"})
	is, err := f.c.Issue(ctx(), githubtest.Owner, githubtest.Repo, 50)
	if err != nil || !is.BodyCut || len(is.Body) > MaxIssueBody {
		t.Fatalf("cut = %v, len %d, %v", is.BodyCut, len(is.Body), err)
	}
}

func TestCommentAndClose(t *testing.T) {
	f := newFixture(t)
	if err := f.c.CommentIssue(ctx(), githubtest.Owner, githubtest.Repo, 1, "Done with Flint"); err != nil {
		t.Fatal(err)
	}
	if err := f.c.CloseIssue(ctx(), githubtest.Owner, githubtest.Repo, 1); err != nil {
		t.Fatal(err)
	}
	if got := f.fake.Comments(); len(got) != 1 || got[0] != "1: Done with Flint" {
		t.Errorf("comments = %q", got)
	}
	if is, _ := f.fake.IssueState(1); is.State != "closed" || is.StateReason != "completed" {
		t.Errorf("state = %q (%q)", is.State, is.StateReason)
	}
	var sawPatch bool
	for _, r := range f.fake.Requests() {
		if r.Auth != "Bearer "+f.fake.Token {
			t.Errorf("%s %s without the token", r.Method, r.Path)
		}
		if r.Method == "PATCH" {
			sawPatch = r.Path == "/api/v3/repos/acme/widgets/issues/1" && r.Body == `{"state":"closed","state_reason":"completed"}`
		}
	}
	if !sawPatch {
		t.Errorf("requests = %v", paths(f.fake))
	}
	if err := f.c.CommentIssue(ctx(), githubtest.Owner, githubtest.Repo, 1, "  "); err == nil {
		t.Error("an empty comment was sent")
	}
	if err := f.c.CommentIssue(ctx(), githubtest.Owner, githubtest.Repo, 1, strings.Repeat("x", maxBodyLen+1)); err == nil {
		t.Error("a too long comment was sent")
	}
}

func TestIssueURL(t *testing.T) {
	f := newFixture(t)
	u, err := f.c.IssueURL("acme", "widgets", 12)
	if err != nil || u != f.fake.Web+"/acme/widgets/issues/12" {
		t.Fatalf("%q, %v", u, err)
	}
	if f.c.Host() != f.auth.Host {
		t.Errorf("Host = %q", f.c.Host())
	}
}
