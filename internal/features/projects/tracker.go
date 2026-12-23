package projects

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"flint/internal/feature"
	"flint/internal/github"
)

// Trackers (docs/design/project-issues.md): the services an item can be
// linked to through its issue key. Only GitHub Issues is built; the
// Tracker interface and the reserved "<provider>:" prefix of the key leave
// room for Linear and Jira, one file each.

// Tracker is an issue tracker that items can be linked to.
type Tracker interface {
	// Name is the tracker's name for people ("GitHub").
	Name() string
	// Host is where it is ("github.com"), for messages.
	Host() string
	// Sources are the project's repositories it serves, or why not.
	Sources(c Config) []Source
	Search(ctx context.Context, src Source, q IssueQuery, limit int) (IssuePage, error)
	Issue(ctx context.Context, ref IssueRef) (TrackerIssue, error)
	// Labeled are the open issues of src with label, newest first, bounded;
	// all says there are no more. A read that finds nothing new is cheap.
	Labeled(ctx context.Context, src Source, label string) (issues []TrackerIssue, all bool, err error)
	// Vouch fills in an issue's Proposed and Outside: who set the label, and
	// who of them and the author does not work on the repository.
	Vouch(ctx context.Context, is TrackerIssue, label string) (TrackerIssue, error)
	Comment(ctx context.Context, ref IssueRef, body string) error
	Close(ctx context.Context, ref IssueRef) error
	// IssueURL is the page of an issue, built from the reference.
	IssueURL(ref IssueRef) (string, error)
	// LinkOK reports whether a link (a pull request's URL) is on the
	// tracker's own site, so a report may name it.
	LinkOK(link string) bool
}

// Errors a tracker's Issue answers with (besides its client's own).
var (
	errIssueNotFound = errors.New("was not found: deleted, transferred or not visible to your account")
	errIssueIsPull   = errors.New("is a pull request")
)

// trackerDown reports the errors that concern the tracker as a whole (a
// rate limit, the sign-in, the time Flint allows), not one issue: asking
// about the other issues would fail the same way.
func trackerDown(err error) bool {
	var rl *github.RateLimitError
	return errors.As(err, &rl) || errors.Is(err, github.ErrNotAuthenticated) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

// providerGitHub is the provider of a reference without a prefix.
const providerGitHub = "github"

// IssueRef names an issue: Provider "github", Space "acme/api", ID "123".
// String is the form of the item file's issue key.
type IssueRef struct {
	Provider string `json:"provider"`
	Space    string `json:"space"`
	ID       string `json:"id"`
}

// IsZero reports a missing reference.
func (r IssueRef) IsZero() bool { return r.ID == "" }

func (r IssueRef) String() string {
	if r.IsZero() {
		return ""
	}
	return r.Space + "#" + r.ID
}

// MarshalText writes the file's form.
func (r IssueRef) MarshalText() ([]byte, error) { return []byte(r.String()), nil }

// Number is the issue's number (GitHub).
func (r IssueRef) Number() int {
	n, _ := strconv.Atoi(r.ID)
	return n
}

// OwnerRepo splits a GitHub reference's space.
func (r IssueRef) OwnerRepo() (owner, name string) {
	owner, name, _ = strings.Cut(r.Space, "/")
	return owner, name
}

// key compares references as GitHub compares names: without case.
func (r IssueRef) key() string { return strings.ToLower(r.Provider + " " + r.String()) }

var (
	providerPrefix = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*:`)
	issueNumber    = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
)

// ParseIssueRef reads an issue key: owner/repo#N for GitHub. A value with a
// provider prefix ("linear:…", "jira:…", "github:…") is refused for now:
// the prefix is kept for the providers to come.
func ParseIssueRef(s string) (IssueRef, error) {
	if providerPrefix.MatchString(s) {
		return IssueRef{}, fmt.Errorf("issue %q: only GitHub issues (owner/repo#123) can be linked so far", s)
	}
	space, id, ok := strings.Cut(s, "#")
	owner, name, ok2 := strings.Cut(space, "/")
	n, err := strconv.Atoi(id)
	if !ok || !ok2 || !github.ValidRepoName(owner) || !github.ValidRepoName(name) || !issueNumber.MatchString(id) || err != nil || !github.ValidIssueNumber(n) {
		return IssueRef{}, fmt.Errorf("issue %q: use owner/repo#123 (a GitHub issue of one of the project's repositories)", s)
	}
	return IssueRef{Provider: providerGitHub, Space: owner + "/" + name, ID: id}, nil
}

// IssueQuery is the filter of Import Issues…: one of the project's
// repositories (Repo, a name from flint-project.json) and GitHub's filter.
type IssueQuery struct {
	Repo      string   `json:"repo"`
	State     string   `json:"state"`
	Labels    []string `json:"labels"`
	Milestone string   `json:"milestone"`
	Assignee  string   `json:"assignee"`
	Search    string   `json:"search"`
}

// Source is a repository of the project as a tracker sees it.
type Source struct {
	// Repo is the repository's name in flint-project.json.
	Repo string `json:"repo"`
	// Space is where its issues are ("acme/api"); "" when it has none here.
	Space string `json:"space"`
	// Problem says why its issues can't be reached ("" when they can).
	Problem string `json:"problem"`
}

// TrackerIssue is an issue as a tracker answers it. Its text is untrusted.
type TrackerIssue struct {
	Ref     IssueRef
	Title   string
	Body    string
	BodyCut bool
	State   string // open or closed
	// Reason is why a closed issue was closed: completed, not_planned,
	// duplicate, other, or "" when the tracker gave none.
	Reason  string
	Labels  []string
	Author  string
	URL     string
	Updated time.Time
	// AuthorWorksHere: the tracker says the author works on the repository.
	AuthorWorksHere bool
	// Proposed and Outside are the item's keys of these names (Vouch).
	Proposed, Outside string
}

// IssuePage is one search's answer.
type IssuePage struct {
	Issues []TrackerIssue
	Total  int
}

// trackerFor is the tracker of a provider (only GitHub now).
func trackerFor(h feature.Host, provider string) (Tracker, error) {
	if provider != providerGitHub {
		return nil, fmt.Errorf("only GitHub issues can be linked so far, not %s", provider)
	}
	gh := h.GitHubIssues()
	if gh == nil {
		return nil, errors.New("GitHub is not available in this Flint")
	}
	return githubTracker{gh}, nil
}

// sourceFor is the source whose space is ref's (as GitHub compares names).
func sourceFor(sources []Source, ref IssueRef) (Source, bool) {
	for _, s := range sources {
		if s.Problem == "" && strings.EqualFold(s.Space, ref.Space) {
			return s, true
		}
	}
	return Source{}, false
}

// githubTracker adapts Host.GitHubIssues.
type githubTracker struct{ gh feature.GitHubIssues }

func (g githubTracker) Name() string { return "GitHub" }

func (g githubTracker) Host() string {
	if h := g.gh.Host(); h != "" {
		return h
	}
	return "GitHub"
}

func (g githubTracker) Sources(c Config) []Source {
	host := g.gh.Host()
	out := make([]Source, 0, len(c.Repositories))
	for _, r := range c.Repositories {
		s := Source{Repo: r.Name}
		if owner, name, ok := github.RepoOnHost(r.URL, host); ok && host != "" {
			s.Space = owner + "/" + name
		} else {
			s.Problem = fmt.Sprintf("%s is not on %s", r.URL, g.Host())
		}
		out = append(out, s)
	}
	return out
}

func (g githubTracker) Search(ctx context.Context, src Source, q IssueQuery, limit int) (IssuePage, error) {
	owner, name, _ := strings.Cut(src.Space, "/")
	page, err := g.gh.SearchIssues(ctx, owner, name, github.IssueQuery{State: q.State, Labels: q.Labels, Milestone: q.Milestone, Assignee: q.Assignee, Search: q.Search}, limit)
	if err != nil {
		return IssuePage{}, err
	}
	out := IssuePage{Total: page.Total}
	for _, is := range page.Issues {
		out.Issues = append(out.Issues, fromGitHub(is))
	}
	return out, nil
}

func fromGitHub(is github.Issue) TrackerIssue {
	return TrackerIssue{
		Ref:   IssueRef{Provider: providerGitHub, Space: is.Owner + "/" + is.Repo, ID: strconv.Itoa(is.Number)},
		Title: is.Title, Body: is.Body, BodyCut: is.BodyCut, State: is.State, Reason: is.StateReason, Labels: is.Labels, Author: is.Author, URL: is.URL, Updated: is.Updated,
		AuthorWorksHere: is.AuthorCollaborates(),
	}
}

// maxLabeled is the most issues with a watched label one look reads.
const maxLabeled = github.MaxSearchResults

func (g githubTracker) Labeled(ctx context.Context, src Source, label string) ([]TrackerIssue, bool, error) {
	owner, name, _ := strings.Cut(src.Space, "/")
	list, all, err := g.gh.LabeledIssues(ctx, owner, name, label, maxLabeled)
	if err != nil {
		return nil, false, err
	}
	out := make([]TrackerIssue, len(list))
	for i, is := range list {
		out[i] = fromGitHub(is)
	}
	return out, all, nil
}

func (g githubTracker) Vouch(ctx context.Context, is TrackerIssue, label string) (TrackerIssue, error) {
	owner, name := is.Ref.OwnerRepo()
	setter, err := g.gh.IssueLabeler(ctx, owner, name, is.Ref.Number(), label)
	if err != nil {
		return is, err
	}
	works, known := map[string]bool{}, map[string]bool{}
	for _, who := range []string{is.Author, setter} {
		if who == is.Author && is.AuthorWorksHere {
			works[who], known[who] = true, true
		} else if !known[who] && who != "" {
			// A member whose membership is private answers as a stranger in
			// the issue itself: ask before saying so.
			if works[who], known[who], err = g.gh.Collaborates(ctx, owner, name, who); err != nil {
				return is, err
			}
		}
	}
	is.Proposed, is.Outside = vouchText(is.Author, setter, label, works, known)
	return is, nil
}

// vouchText are the proposed and outside keys for an issue by author whose
// label was set by setter ("" when the tracker does not say). An author the
// tracker's own answer does not vouch for counts as outside, asked or not.
func vouchText(author, setter, label string, works, known map[string]bool) (proposed, outside string) {
	proposed = fmt.Sprintf("the label %q", label)
	if setter != "" {
		proposed += ", set by " + setter
	}
	var notes []string
	switch {
	case author == "":
		notes = append(notes, "GitHub does not say who wrote the issue")
	case works[author]:
	case author == setter:
		return proposed, author + ", who wrote the issue and set the label, is not a collaborator"
	default:
		notes = append(notes, author+", who wrote the issue, is not a collaborator")
	}
	switch {
	case setter == "":
		notes = append(notes, "GitHub does not say who set the label")
	case works[setter]:
	case known[setter]:
		notes = append(notes, setter+", who set the label, is not a collaborator")
	default:
		notes = append(notes, "Flint could not check whether "+setter+", who set the label, is a collaborator")
	}
	return proposed, strings.Join(notes, "; ")
}

func (g githubTracker) Issue(ctx context.Context, ref IssueRef) (TrackerIssue, error) {
	owner, name := ref.OwnerRepo()
	is, err := g.gh.Issue(ctx, owner, name, ref.Number())
	switch {
	case errors.Is(err, github.ErrIssueNotFound):
		return TrackerIssue{}, errIssueNotFound
	case errors.Is(err, github.ErrIsPullRequest):
		return TrackerIssue{}, errIssueIsPull
	case err != nil:
		return TrackerIssue{}, err
	}
	return fromGitHub(is), nil
}

func (g githubTracker) Comment(ctx context.Context, ref IssueRef, body string) error {
	owner, name := ref.OwnerRepo()
	return g.gh.CommentIssue(ctx, owner, name, ref.Number(), body)
}

func (g githubTracker) Close(ctx context.Context, ref IssueRef) error {
	owner, name := ref.OwnerRepo()
	return g.gh.CloseIssue(ctx, owner, name, ref.Number())
}

func (g githubTracker) IssueURL(ref IssueRef) (string, error) {
	owner, name := ref.OwnerRepo()
	return g.gh.IssueURL(owner, name, ref.Number())
}

func (g githubTracker) LinkOK(link string) bool {
	web := g.gh.WebURL()
	if web == "" {
		return false
	}
	return sameSite(link, web)
}
