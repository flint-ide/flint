package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// The issues that carry a label, and who put it there: what the Projects
// feature reads for "propose issues with a label"
// (docs/design/project-issues.md).

// maxEventPages bounds how much of an issue's history is read to find who
// set its label (100 events a page, oldest first).
const maxEventPages = 5

// CheckLabel checks a label to watch: one name, no list.
func CheckLabel(label string) error {
	switch {
	case strings.TrimSpace(label) == "" || strings.TrimSpace(label) != label:
		return errors.New("give one label's name")
	case strings.Contains(label, ","):
		return errors.New("a label with a comma can't be used: GitHub reads it as several")
	}
	return checkValue("the label", label)
}

// LabeledIssues are the open issues of owner/name that carry label, newest
// first, at most limit (1 to MaxSearchResults); all says that there are no
// more. It is a conditional request: nothing new costs no rate limit.
func (c *Client) LabeledIssues(ctx context.Context, owner, name, label string, limit int) (issues []Issue, all bool, err error) {
	if !validName(owner) || !validName(name) {
		return nil, false, fmt.Errorf("%q is not a GitHub repository", owner+"/"+name)
	}
	if err := CheckLabel(label); err != nil {
		return nil, false, err
	}
	a, err := c.auth()
	if err != nil {
		return nil, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	limit = min(max(limit, 1), MaxSearchResults)
	v := url.Values{"labels": {label}, "state": {"open"}, "sort": {"created"}, "direction": {"desc"}, "per_page": {fmt.Sprint(limit)}}
	var list []restIssue
	if err := c.getJSON(ctx, a, call{url: rest(a, "/repos/%s/%s/issues", owner, name) + "?" + v.Encode(), conditional: true}, &list); err != nil {
		return nil, false, err
	}
	for _, r := range list {
		o, n, ok := repoOf(a, r.RepositoryURL)
		if !ok || !strings.EqualFold(o, owner) || !strings.EqualFold(n, name) || r.isPull() || !ValidIssueNumber(r.Number) {
			continue
		}
		if is := r.issue(a, o, n); is.State == "open" && is.HasLabel(label) {
			issues = append(issues, is)
		}
	}
	return issues, len(list) < limit, nil
}

// HasLabel compares as GitHub does: without case.
func (i Issue) HasLabel(label string) bool {
	for _, l := range i.Labels {
		if strings.EqualFold(l, label) {
			return true
		}
	}
	return false
}

// AuthorCollaborates reports whether the issue's author works on the
// repository: its owner, a member of the owning organization or a
// collaborator, as GitHub says in the issue itself.
func (i Issue) AuthorCollaborates() bool {
	switch i.Association {
	case "OWNER", "MEMBER", "COLLABORATOR":
		return true
	}
	return false
}

// IssueLabeler is who last put label on an issue; "" when its history does
// not say, or is longer than Flint reads.
func (c *Client) IssueLabeler(ctx context.Context, owner, name string, number int, label string) (string, error) {
	if err := checkIssue(owner, name, number); err != nil {
		return "", err
	}
	a, err := c.auth()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	login, pages := "", 0
	err = c.pages(ctx, a, rest(a, "/repos/%s/%s/issues/%d/events", owner, name, number)+"?per_page=100", maxEventPages, func(body []byte) error {
		var events []struct {
			Event string `json:"event"`
			Actor struct {
				Login string `json:"login"`
			} `json:"actor"`
			Label struct {
				Name string `json:"name"`
			} `json:"label"`
		}
		if err := json.Unmarshal(body, &events); err != nil {
			return fmt.Errorf("unexpected answer from GitHub (events of #%d): %w", number, err)
		}
		pages++
		for _, e := range events {
			if e.Event == "labeled" && strings.EqualFold(e.Label.Name, label) {
				login = e.Actor.Login
			}
		}
		return nil
	})
	if pages == maxEventPages {
		login = "" // a later page may name someone else
	}
	return login, err
}

// Collaborates reports whether login may work on the repository; known is
// false when GitHub does not tell this account (only people who can push
// may ask).
func (c *Client) Collaborates(ctx context.Context, owner, name, login string) (yes, known bool, err error) {
	if !validName(owner) || !validName(name) {
		return false, false, fmt.Errorf("%q is not a GitHub repository", owner+"/"+name)
	}
	if !loginRE.MatchString(login) {
		return false, false, nil // a bot ("name[bot]") or a deleted account: GitHub has no answer
	}
	a, err := c.auth()
	if err != nil {
		return false, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	err = c.getJSON(ctx, a, call{url: rest(a, "/repos/%s/%s/collaborators/%s", owner, name, login)}, nil)
	switch {
	case err == nil:
		return true, true, nil
	case isStatus(err, http.StatusNotFound):
		return false, true, nil
	case isStatus(err, http.StatusForbidden):
		return false, false, nil
	}
	return false, false, err
}
