package github

import (
	"testing"

	"flint/internal/github/githubtest"
)

func TestLabeledIssues(t *testing.T) {
	fx := newFixture(t)
	c, fake := fx.c, fx.fake
	fake.SetIssue(githubtest.Issue{Number: 40, Title: "New", State: "open", Labels: []string{"Agent"}, Author: "mallory"})
	fake.SetIssue(githubtest.Issue{Number: 41, Title: "Newer", State: "open", Labels: []string{"bug", "agent"}, Author: "octocat", Association: "OWNER", Labelers: []string{"x", "alice"}})
	fake.SetIssue(githubtest.Issue{Number: 42, Title: "Closed", State: "closed", Labels: []string{"agent"}})
	fake.SetIssue(githubtest.Issue{Number: 43, Title: "Moved", State: "open", Labels: []string{"agent"}, Repo: "acme/other"})
	for i := range 2 {
		got, all, err := c.LabeledIssues(t.Context(), "acme", "widgets", "agent", 50)
		if err != nil || !all || len(got) != 2 || got[0].Number != 41 || got[1].Number != 40 {
			t.Fatalf("read %d: %+v, %v, %v", i, got, all, err)
		}
		if !got[0].AuthorCollaborates() || got[1].AuthorCollaborates() {
			t.Errorf("associations: %q, %q", got[0].Association, got[1].Association)
		}
	}
	if fake.NotModified() != 1 {
		t.Errorf("the second read was not conditional")
	}
	if _, all, err := c.LabeledIssues(t.Context(), "acme", "widgets", "agent", 1); err != nil || all {
		t.Errorf("a full page says it is all: %v", err)
	}
	for _, label := range []string{"", " agent", "a,b", "a\nb", `a"b`} {
		if _, _, err := c.LabeledIssues(t.Context(), "acme", "widgets", label, 5); err == nil {
			t.Errorf("label %q was accepted", label)
		}
	}
	if who, err := c.IssueLabeler(t.Context(), "acme", "widgets", 41, "agent"); err != nil || who != "alice" {
		t.Errorf("labeler = %q, %v", who, err)
	}
	if who, err := c.IssueLabeler(t.Context(), "acme", "widgets", 40, "agent"); err != nil || who != "mallory" {
		t.Errorf("labeler = %q, %v", who, err)
	}
	if who, err := c.IssueLabeler(t.Context(), "acme", "widgets", 41, "other"); err != nil || who != "" {
		t.Errorf("labeler of a label it does not have = %q, %v", who, err)
	}
}

func TestCollaborates(t *testing.T) {
	fx := newFixture(t)
	c, fake := fx.c, fx.fake
	ask := func(login string) [2]bool {
		yes, known, err := c.Collaborates(t.Context(), "acme", "widgets", login)
		if err != nil {
			t.Fatal(err)
		}
		return [2]bool{yes, known}
	}
	if got := ask("alice"); got != [2]bool{false, false} {
		t.Errorf("without the right to ask: %v", got)
	}
	fake.SetCollaborators("alice")
	if got := ask("alice"); got != [2]bool{true, true} {
		t.Errorf("alice: %v", got)
	}
	if got := ask("mallory"); got != [2]bool{false, true} {
		t.Errorf("mallory: %v", got)
	}
	if got := ask("github-actions[bot]"); got != [2]bool{false, false} {
		t.Errorf("a bot: %v", got)
	}
}
