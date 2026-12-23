package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Issues: what the Projects feature reads from and writes to GitHub Issues
// (docs/design/project-issues.md). Owners, names and numbers are validated
// before a URL is built, search strings are built from validated parts with
// Flint's own repository qualifier, and answers from another repository or
// that are pull requests are dropped.

// Bounds of the issue calls.
const (
	// MaxIssueBody is how much of an issue's text Flint keeps (longer
	// texts are cut; the import cuts further).
	MaxIssueBody = 256 << 10
	// MaxSearchResults is the most issues one search returns (one page).
	MaxSearchResults = 100
	maxQueryValue    = 100
	maxQueryLabels   = 10
	maxQueryText     = 256
	// maxIssueNumber is 2³¹−1, GitHub's own bound.
	maxIssueNumber = 1<<31 - 1
	// issueAnswerLimit caps one issue's JSON (the body is JSON-escaped).
	issueAnswerLimit = 4 << 20
)

var (
	// ErrIssueNotFound: the issue does not exist, was transferred to
	// another repository, or the account can't see it.
	ErrIssueNotFound = errors.New("not found: deleted, transferred or not visible to your account")
	// ErrIsPullRequest: the number is a pull request's.
	ErrIsPullRequest = errors.New("is a pull request")
)

// IssueQuery is a filter of a repository's issues. Every value is checked
// before it becomes part of a search.
type IssueQuery struct {
	// State is open (also for ""), closed or all.
	State string `json:"state"`
	// Labels must all be on an issue.
	Labels []string `json:"labels"`
	// Milestone is a milestone's title.
	Milestone string `json:"milestone"`
	// Assignee is a login, or "none" for issues without one.
	Assignee string `json:"assignee"`
	// Search is free text in GitHub's search syntax, without qualifiers that
	// reach other repositories or pull requests.
	Search string `json:"search"`
}

// Issue is one GitHub issue. Its text is untrusted input: anyone who can
// open an issue on the repository wrote it.
type Issue struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	// Body is at most MaxIssueBody bytes; BodyCut says it was longer.
	Body    string `json:"body"`
	BodyCut bool   `json:"bodyCut"`
	// State is open or closed.
	State string `json:"state"`
	// StateReason is why a closed issue was closed: completed, not_planned,
	// duplicate, "other" for a value Flint doesn't know, or "" when GitHub
	// gave none (older issues) or the issue is open.
	StateReason string   `json:"stateReason"`
	Labels      []string `json:"labels"`
	Author      string   `json:"author"`
	// Association is what GitHub says the author is to the repository
	// (OWNER, MEMBER, COLLABORATOR, CONTRIBUTOR, NONE, …).
	Association string `json:"association"`
	// URL is the issue's page, built by Flint on the configured web host.
	URL     string    `json:"url"`
	Updated time.Time `json:"updated"`
	// Owner and Repo are the repository the answer came from.
	Owner string `json:"owner"`
	Repo  string `json:"repo"`
}

// IssuePage is one page of search results.
type IssuePage struct {
	Issues []Issue `json:"issues"`
	// Total is how many issues GitHub found (more than Issues when the
	// search found more than one page).
	Total int `json:"total"`
}

// RepoOnHost reads owner and name from a git remote URL (https, ssh,
// scp-like) when it points to host, the configured GitHub host.
func RepoOnHost(raw, host string) (owner, name string, ok bool) {
	h, o, n, valid := parseRemoteURL(raw)
	if !valid || !hostMatches(h, host) {
		return "", "", false
	}
	return o, n, true
}

// ValidRepoName reports whether s is an owner or repository name GitHub
// allows.
func ValidRepoName(s string) bool { return validName(s) }

// ValidIssueNumber reports whether n can be an issue's number.
func ValidIssueNumber(n int) bool { return n >= 1 && n <= maxIssueNumber }

// Host is the configured GitHub host (github.com, ghe.example.com), also
// when nobody is signed in; "" when the settings name no valid host.
func (c *Client) Host() string {
	a, _ := c.auth()
	return a.Host
}

// WebURL is the configured host's site (https://github.com); "" as Host.
func (c *Client) WebURL() string {
	a, _ := c.auth()
	return strings.TrimRight(a.Web, "/")
}

// IssueURL is the page of an issue on the configured host.
func (c *Client) IssueURL(owner, name string, number int) (string, error) {
	if err := checkIssue(owner, name, number); err != nil {
		return "", err
	}
	web := c.WebURL()
	if web == "" {
		return "", errors.New("no GitHub host is configured (Settings ▸ GitHub)")
	}
	return issueURL(web, owner, name, number), nil
}

func issueURL(web, owner, name string, number int) string {
	return fmt.Sprintf("%s/%s/%s/issues/%d", strings.TrimRight(web, "/"), url.PathEscape(owner), url.PathEscape(name), number)
}

func checkIssue(owner, name string, number int) error {
	if !validName(owner) || !validName(name) {
		return fmt.Errorf("%q is not a GitHub repository", owner+"/"+name)
	}
	if !ValidIssueNumber(number) {
		return fmt.Errorf("%d is not an issue number", number)
	}
	return nil
}

var (
	loginRE = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	// widening are qualifiers that would reach beyond the repository (GitHub
	// ORs repeated repo: qualifiers) or to pull requests.
	widening = []string{"repo:", "org:", "user:", "owner:", "is:pr", "type:pr", "is:pull-request", "type:pull-request"}
)

// checkValue checks one value of a query: bounded, one line, no quote.
func checkValue(what, v string) error {
	switch {
	case utf8.RuneCountInString(v) > maxQueryValue:
		return fmt.Errorf("%s is longer than %d characters", what, maxQueryValue)
	case strings.ContainsFunc(v, unicode.IsControl):
		return fmt.Errorf("%s contains control characters", what)
	case strings.Contains(v, `"`):
		return fmt.Errorf("%s contains a quote", what)
	}
	return nil
}

// SearchString builds the search for owner/name and q: Flint's repository
// and is:issue qualifiers, then the checked filter.
func SearchString(owner, name string, q IssueQuery) (string, error) {
	if !validName(owner) || !validName(name) {
		return "", fmt.Errorf("%q is not a GitHub repository", owner+"/"+name)
	}
	parts := []string{"repo:" + owner + "/" + name, "is:issue"}
	switch q.State {
	case "", "open":
		parts = append(parts, "state:open")
	case "closed":
		parts = append(parts, "state:closed")
	case "all":
	default:
		return "", fmt.Errorf("state %q: use open, closed or all", q.State)
	}
	if len(q.Labels) > maxQueryLabels {
		return "", fmt.Errorf("at most %d labels", maxQueryLabels)
	}
	for _, l := range q.Labels {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if err := checkValue("a label", l); err != nil {
			return "", err
		}
		parts = append(parts, `label:"`+l+`"`)
	}
	if m := strings.TrimSpace(q.Milestone); m != "" {
		if err := checkValue("the milestone", m); err != nil {
			return "", err
		}
		parts = append(parts, `milestone:"`+m+`"`)
	}
	switch who := strings.TrimSpace(q.Assignee); {
	case who == "":
	case strings.EqualFold(who, "none"):
		parts = append(parts, "no:assignee")
	case loginRE.MatchString(who):
		parts = append(parts, "assignee:"+who)
	default:
		return "", fmt.Errorf("assignee %q: use a GitHub login, or none", who)
	}
	if text := strings.TrimSpace(q.Search); text != "" {
		switch {
		case utf8.RuneCountInString(text) > maxQueryText:
			return "", fmt.Errorf("the search is longer than %d characters", maxQueryText)
		case strings.ContainsFunc(text, unicode.IsControl):
			return "", errors.New("the search contains control characters")
		}
		for _, word := range strings.Fields(strings.ToLower(text)) {
			word = strings.TrimLeft(word, `-("`)
			for _, w := range widening {
				if strings.HasPrefix(word, w) {
					return "", fmt.Errorf("the search can't use %s: Flint searches the repository you picked, and issues only", strings.TrimSuffix(w, ":"))
				}
			}
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, " "), nil
}

// restIssue is an issue as the REST API answers it (also in search results).
type restIssue struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	State       string `json:"state"`
	StateReason string `json:"state_reason"`
	Labels      []struct {
		Name string `json:"name"`
	} `json:"labels"`
	User struct {
		Login string `json:"login"`
	} `json:"user"`
	Association   string          `json:"author_association"`
	UpdatedAt     time.Time       `json:"updated_at"`
	RepositoryURL string          `json:"repository_url"`
	PullRequest   json.RawMessage `json:"pull_request"`
}

func (r restIssue) isPull() bool {
	return len(r.PullRequest) > 0 && string(r.PullRequest) != "null"
}

// repoOf reads owner and name from an answer's repository_url when it is
// on the API's origin.
func repoOf(a Auth, raw string) (owner, name string, ok bool) {
	if !sameOrigin(raw, a.API) {
		return "", "", false
	}
	base := strings.TrimRight(a.API, "/") + "/repos/"
	rest, found := strings.CutPrefix(raw, base)
	if !found {
		// The API's path may differ in case or escaping: compare paths.
		u, err := url.Parse(raw)
		b, err2 := url.Parse(base)
		if err != nil || err2 != nil || !strings.HasPrefix(u.Path, b.Path) {
			return "", "", false
		}
		rest = strings.TrimPrefix(u.Path, b.Path)
	}
	o, n, cut := strings.Cut(strings.Trim(rest, "/"), "/")
	if !cut || !validName(o) || !validName(n) {
		return "", "", false
	}
	return o, n, true
}

func (r restIssue) issue(a Auth, owner, name string) Issue {
	body := strings.ToValidUTF8(r.Body, "")
	cut := false
	if len(body) > MaxIssueBody {
		body = body[:MaxIssueBody]
		for !utf8.ValidString(body) {
			body = body[:len(body)-1]
		}
		cut = true
	}
	labels := []string{}
	for _, l := range r.Labels {
		if l.Name != "" {
			labels = append(labels, l.Name)
		}
	}
	state, reason := "open", ""
	if strings.EqualFold(r.State, "closed") {
		state, reason = "closed", stateReason(r.StateReason)
	}
	return Issue{
		Number: r.Number, Title: strings.ToValidUTF8(r.Title, ""), Body: body, BodyCut: cut, State: state, StateReason: reason, Labels: labels,
		Author: r.User.Login, Association: r.Association, URL: issueURL(a.Web, owner, name, r.Number), Updated: r.UpdatedAt, Owner: owner, Repo: name,
	}
}

// stateReason is a closed issue's state_reason as Flint knows it: one of
// GitHub's values, "" for none, "other" for anything else.
func stateReason(s string) string {
	switch s = strings.ToLower(strings.TrimSpace(s)); s {
	case "", "completed", "not_planned", "duplicate":
		return s
	case "reopened":
		// A closed issue that was reopened once and closed again without a
		// reason: GitHub keeps the old value.
		return ""
	}
	return "other"
}

// SearchIssues runs one search of owner/name's issues (no further pages):
// at most limit (1 to MaxSearchResults) issues, most recently updated
// first. Answers from another repository and pull requests are dropped.
func (c *Client) SearchIssues(ctx context.Context, owner, name string, q IssueQuery, limit int) (IssuePage, error) {
	s, err := SearchString(owner, name, q)
	if err != nil {
		return IssuePage{}, err
	}
	limit = min(max(limit, 1), MaxSearchResults)
	a, err := c.auth()
	if err != nil {
		return IssuePage{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	v := url.Values{"q": {s}, "per_page": {fmt.Sprint(limit)}, "sort": {"updated"}, "order": {"desc"}}
	var r struct {
		Total int         `json:"total_count"`
		Items []restIssue `json:"items"`
	}
	if err := c.getJSON(ctx, a, call{url: strings.TrimRight(a.API, "/") + "/search/issues?" + v.Encode()}, &r); err != nil {
		return IssuePage{}, err
	}
	page := IssuePage{Issues: []Issue{}, Total: r.Total}
	for _, it := range r.Items {
		o, n, ok := repoOf(a, it.RepositoryURL)
		if !ok || !strings.EqualFold(o, owner) || !strings.EqualFold(n, name) || it.isPull() || !ValidIssueNumber(it.Number) {
			continue
		}
		if len(page.Issues) < limit {
			page.Issues = append(page.Issues, it.issue(a, o, n))
		}
	}
	page.Total = max(page.Total, len(page.Issues))
	return page, nil
}

// Issue reads one issue (a conditional request: an unchanged issue costs
// no rate limit). ErrIssueNotFound for 404 or an answer from another
// repository (transferred), ErrIsPullRequest for a pull request.
func (c *Client) Issue(ctx context.Context, owner, name string, number int) (Issue, error) {
	if err := checkIssue(owner, name, number); err != nil {
		return Issue{}, err
	}
	a, err := c.auth()
	if err != nil {
		return Issue{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	var r restIssue
	err = c.getJSON(ctx, a, call{url: rest(a, "/repos/%s/%s/issues/%d", owner, name, number), conditional: true, limit: issueAnswerLimit}, &r)
	switch {
	case isStatus(err, http.StatusNotFound), isStatus(err, http.StatusGone):
		return Issue{}, ErrIssueNotFound
	case err != nil:
		return Issue{}, err
	case r.isPull():
		return Issue{}, ErrIsPullRequest
	}
	o, n, ok := repoOf(a, r.RepositoryURL)
	if !ok || !strings.EqualFold(o, owner) || !strings.EqualFold(n, name) || r.Number != number {
		return Issue{}, ErrIssueNotFound
	}
	return r.issue(a, o, n), nil
}

// CommentIssue adds a comment to an issue.
func (c *Client) CommentIssue(ctx context.Context, owner, name string, number int, body string) error {
	if err := checkIssue(owner, name, number); err != nil {
		return err
	}
	if strings.TrimSpace(body) == "" || len(body) > maxBodyLen {
		return fmt.Errorf("a comment must have 1 to %d bytes", maxBodyLen)
	}
	a, err := c.auth()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return c.getJSON(ctx, a, call{method: http.MethodPost, url: rest(a, "/repos/%s/%s/issues/%d/comments", owner, name, number),
		body: map[string]string{"body": body}}, nil)
}

// CloseIssue closes an issue as completed.
func (c *Client) CloseIssue(ctx context.Context, owner, name string, number int) error {
	if err := checkIssue(owner, name, number); err != nil {
		return err
	}
	a, err := c.auth()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return c.getJSON(ctx, a, call{method: http.MethodPatch, url: rest(a, "/repos/%s/%s/issues/%d", owner, name, number),
		body: map[string]string{"state": "closed", "state_reason": "completed"}}, nil)
}
