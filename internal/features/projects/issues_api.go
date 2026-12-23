package projects

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"flint/internal/prompts"
	"flint/internal/settings"
)

// The bound API of issues (docs/design/project-issues.md): Import Issues…,
// Refresh from Issues, Use Issue Title, Report to Issue… and opening an
// issue. The UI passes folders, repository names, issue numbers and item
// ids only, never issue text or URLs: Go fetches and builds everything it
// writes or sends.

// IssueSettings is the "projectIssues" key of settings.json.
type IssueSettings struct {
	// WriteBack offers Report to Issue… on finished linked items (off by
	// default; every report still asks).
	WriteBack bool `json:"writeBack"`
	// MaxResults bounds a preview and an import (1 to 100).
	MaxResults int `json:"maxResults"`
	// WatchMinutes is how often the labels the user asked to be proposed
	// are looked at.
	WatchMinutes int `json:"watchMinutes"`
}

const (
	defaultMaxResults   = 50
	maxMaxResults       = 100
	defaultWatchMinutes = 15
	minWatchMinutes     = 5
	maxWatchMinutes     = 24 * 60
	// issueTimeout bounds one import, refresh or report (the client bounds
	// each request too).
	issueTimeout = 5 * time.Minute
	// issueFetchers is how many issues are read at a time.
	issueFetchers = 4
)

// IssuesSection is the "projectIssues" key.
var IssuesSection = &settings.Section[IssueSettings]{
	Key: "projectIssues",
	Default: func() IssueSettings {
		return IssueSettings{MaxResults: defaultMaxResults, WatchMinutes: defaultWatchMinutes}
	},
	Normalize: func(s IssueSettings) IssueSettings {
		if s.MaxResults < 1 || s.MaxResults > maxMaxResults {
			s.MaxResults = defaultMaxResults
		}
		if s.WatchMinutes < minWatchMinutes || s.WatchMinutes > maxWatchMinutes {
			s.WatchMinutes = defaultWatchMinutes
		}
		return s
	},
	Check: func(s IssueSettings) error {
		if s.MaxResults < 1 || s.MaxResults > maxMaxResults {
			return fmt.Errorf("projectIssues.maxResults must be between 1 and %d", maxMaxResults)
		}
		if s.WatchMinutes < minWatchMinutes || s.WatchMinutes > maxWatchMinutes {
			return fmt.Errorf("projectIssues.watchMinutes must be between %d and %d", minWatchMinutes, maxWatchMinutes)
		}
		return nil
	},
}

func (a *API) issueSettings() IssueSettings { return IssuesSection.Get(a.host.Settings()) }

var errIssuesUntrusted = errors.New("trust the project's folder first: its repositories decide which issues Flint reads and writes with your account")

// IssueView is an item's link to an issue, as the panel shows it.
type IssueView struct {
	// Ref is the issue key's value ("acme/api#123"); Tracker names the
	// tracker ("GitHub").
	Ref     string `json:"ref"`
	Tracker string `json:"tracker"`
	// State is the issue's state at the last import or refresh ("" when
	// unknown).
	State string `json:"state"`
	// Problem says why the link can't be used (refresh and report skip it).
	Problem string `json:"problem"`
	// Conflict is the issue's title when the last refresh found both sides
	// changed it (offer Use Issue Title).
	Conflict string `json:"conflict"`
	// Report: Report to Issue… applies (write-back on, item done, delivered
	// work not reported yet).
	Report bool `json:"report"`
	// Proposed says that Flint proposed the item from the issue and why
	// ("" for an imported one); Outside who had a part in that without
	// working on the repository ("" for nobody). Plain text.
	Proposed string `json:"proposed"`
	Outside  string `json:"outside"`
}

// issueProject checks a project for an issue operation: known, in the
// current format, trusted, with a tracker.
func (a *API) issueProject(folder string) (string, Config, Tracker, error) {
	real, _, err := a.known(folder)
	if err != nil {
		return "", Config{}, nil, err
	}
	c, err := LoadConfig(real)
	if err != nil {
		return "", Config{}, nil, err
	}
	if err := writable(c); err != nil {
		return "", Config{}, nil, err
	}
	if !a.host.Trusted(real) {
		return "", Config{}, nil, errIssuesUntrusted
	}
	tr, err := trackerFor(a.host, providerGitHub)
	if err != nil {
		return "", Config{}, nil, err
	}
	return real, c, tr, nil
}

// IssueSources is what Import Issues… offers for a project.
type IssueSources struct {
	Tracker string   `json:"tracker"`
	Host    string   `json:"host"`
	Sources []Source `json:"sources"`
	// MaxResults is projectIssues.maxResults.
	MaxResults int `json:"maxResults"`
	// Problem says why nothing can be imported ("" when something can).
	Problem string `json:"problem"`
	// Watches are the labels whose issues Flint proposes, and WatchMinutes
	// how often it looks (projectIssues.watchMinutes).
	Watches      []IssueWatchView `json:"watches"`
	WatchMinutes int              `json:"watchMinutes"`
}

// IssueSources lists the project's repositories whose issues can be
// imported, and why the others can't.
func (a *API) IssueSources(folder string) (IssueSources, error) {
	real, c, tr, err := a.issueProject(folder)
	if err != nil {
		return IssueSources{}, err
	}
	set := a.issueSettings()
	out := IssueSources{Tracker: tr.Name(), Host: tr.Host(), Sources: tr.Sources(c), MaxResults: set.MaxResults, Watches: a.watchViews(real), WatchMinutes: set.WatchMinutes}
	switch {
	case len(out.Sources) == 0:
		out.Problem = fmt.Sprintf("the project lists no repositories: add them to %s to import their issues", ConfigFile)
	case !slices.ContainsFunc(out.Sources, func(s Source) bool { return s.Problem == "" }):
		out.Problem = fmt.Sprintf("none of the project's repositories is on %s", tr.Host())
	}
	return out, nil
}

// IssueRow is one issue of a preview. Title and Excerpt are plain text.
type IssueRow struct {
	Number  int      `json:"number"`
	Ref     string   `json:"ref"`
	Title   string   `json:"title"`
	State   string   `json:"state"`
	Labels  []string `json:"labels"`
	Author  string   `json:"author"`
	Updated string   `json:"updated"`
	Excerpt string   `json:"excerpt"`
	// ImportedAs is the id of the item linked to the issue ("" when none).
	ImportedAs string `json:"importedAs"`
}

// IssuePreview is what a search found.
type IssuePreview struct {
	Repo   string     `json:"repo"`
	Issues []IssueRow `json:"issues"`
	// Total is how many issues the tracker found; More says so when it is
	// more than shown.
	Total int    `json:"total"`
	More  string `json:"more"`
}

func (a *API) source(c Config, tr Tracker, repo string) (Source, error) {
	for _, s := range tr.Sources(c) {
		if s.Repo != repo {
			continue
		}
		if s.Problem != "" {
			return Source{}, fmt.Errorf("%s: %s", repo, s.Problem)
		}
		return s, nil
	}
	return Source{}, fmt.Errorf("the project has no repository %q", repo)
}

// PreviewIssues searches the issues of one of the project's repositories
// (q.Repo) and marks those already linked by an item.
func (a *API) PreviewIssues(folder string, q IssueQuery) (IssuePreview, error) {
	real, c, tr, err := a.issueProject(folder)
	if err != nil {
		return IssuePreview{}, err
	}
	src, err := a.source(c, tr, q.Repo)
	if err != nil {
		return IssuePreview{}, err
	}
	ctx, cancel := a.ctx(issueTimeout)
	defer cancel()
	limit := a.issueSettings().MaxResults
	page, err := tr.Search(ctx, src, q, limit)
	if err != nil {
		return IssuePreview{}, err
	}
	a.mu.Lock()
	linked := linkedIssues(real)
	a.mu.Unlock()
	out := IssuePreview{Repo: q.Repo, Issues: []IssueRow{}, Total: page.Total}
	for _, is := range page.Issues {
		labels, _ := cleanLabels(is.Labels)
		out.Issues = append(out.Issues, IssueRow{
			Number: is.Ref.Number(), Ref: is.Ref.String(), Title: cleanTitle(is.Title, is.Ref.ID), State: issueState(is.State), Labels: labels,
			Author: is.Author, Updated: is.Updated.UTC().Format(time.RFC3339), Excerpt: excerpt(is.Body), ImportedAs: linked[is.Ref.key()],
		})
	}
	if page.Total > len(out.Issues) {
		out.More = fmt.Sprintf("showing %d of %d: narrow the filter", len(out.Issues), page.Total)
	}
	return out, nil
}

// linkedIssues maps every issue linked by a file in items/ (problem files
// too, when their front matter parses) to the file's id. Callers hold mu.
func linkedIssues(real string) map[string]string {
	out := map[string]string{}
	files, _ := prompts.ReadDir(filepath.Join(real, ItemsDir), real, MaxItems)
	slices.SortFunc(files, func(x, y prompts.File) int { return strings.Compare(x.Name, y.Name) })
	for _, f := range files {
		if f.Err != nil {
			continue
		}
		fields, _, err := prompts.FrontMatter(f.Data)
		if err != nil {
			continue
		}
		for _, fl := range fields {
			if fl.Key != "issue" {
				continue
			}
			if ref, err := ParseIssueRef(fl.Value); err == nil {
				if _, ok := out[ref.key()]; !ok {
					out[ref.key()] = f.Name
				}
			}
		}
	}
	return out
}

// ImportedIssue is an item an import created.
type ImportedIssue struct {
	Ref   string `json:"ref"`
	ID    string `json:"id"`
	Title string `json:"title"`
	Path  string `json:"path"`
}

// SkippedIssue is an issue an import did not create an item for.
type SkippedIssue struct {
	Ref    string `json:"ref"`
	Reason string `json:"reason"`
}

// ImportResult is what an import did.
type ImportResult struct {
	Created []ImportedIssue `json:"created"`
	Skipped []SkippedIssue  `json:"skipped"`
	// Notes are what was left out (labels past the limit).
	Notes []string `json:"notes"`
}

// fetched is one issue read for an import or a refresh.
type fetched struct {
	ref   IssueRef
	issue TrackerIssue
	err   error
}

// fetchIssues reads refs, issueFetchers at a time, in their order.
func fetchIssues(ctx context.Context, tr Tracker, refs []IssueRef) []fetched {
	out := make([]fetched, len(refs))
	sem := make(chan struct{}, issueFetchers)
	var wg sync.WaitGroup
	for i, ref := range refs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			is, err := tr.Issue(ctx, ref)
			out[i] = fetched{ref: ref, issue: is, err: err}
		}()
	}
	wg.Wait()
	return out
}

// trackerMiss reports the answers that concern one issue (gone, a pull
// request), not the client.
func trackerMiss(err error) bool {
	return errors.Is(err, errIssueNotFound) || errors.Is(err, errIssueIsPull)
}

// ImportIssues makes an item from each of the issues numbers of the
// project's repository repo, linked to its issue. Go reads each issue
// again: what is written is the tracker's text. An issue already linked by
// a file of the project is skipped.
func (a *API) ImportIssues(folder, repo string, numbers []int) (ImportResult, error) {
	real, c, tr, err := a.issueProject(folder)
	if err != nil {
		return ImportResult{}, err
	}
	if err := checkNumbers(numbers, a.issueSettings().MaxResults); err != nil {
		return ImportResult{}, err
	}
	src, err := a.source(c, tr, repo)
	if err != nil {
		return ImportResult{}, err
	}
	refs := make([]IssueRef, len(numbers))
	for i, n := range numbers {
		refs[i] = IssueRef{Provider: providerGitHub, Space: src.Space, ID: fmt.Sprint(n)}
	}
	ctx, cancel := a.ctx(issueTimeout)
	defer cancel()
	got := fetchIssues(ctx, tr, refs)
	for _, f := range got {
		if f.err != nil && !trackerMiss(f.err) {
			return ImportResult{}, f.err
		}
	}
	res := ImportResult{Created: []ImportedIssue{}, Skipped: []SkippedIssue{}, Notes: []string{}}
	a.mu.Lock()
	linked := linkedIssues(real)
	for _, f := range got {
		if f.err != nil {
			res.Skipped = append(res.Skipped, SkippedIssue{Ref: f.ref.String(), Reason: f.err.Error()})
			continue
		}
		ref := f.issue.Ref
		if id, ok := linked[ref.key()]; ok {
			res.Skipped = append(res.Skipped, SkippedIssue{Ref: ref.String(), Reason: "already in the project as " + id})
			continue
		}
		parts := itemFromIssue(f.issue)
		it, err := a.writeNewItem(real, c, ItemID(parts.Title), func(id string) ([]byte, error) { return BuildIssueItemFile(id, repo, f.issue, c) })
		if err != nil {
			res.Skipped = append(res.Skipped, SkippedIssue{Ref: ref.String(), Reason: err.Error()})
			continue
		}
		linked[ref.key()] = it.ID
		res.Created = append(res.Created, ImportedIssue{Ref: ref.String(), ID: it.ID, Title: it.Title, Path: ItemFile(real, it.ID)})
		if parts.Dropped > 0 {
			res.Notes = append(res.Notes, fmt.Sprintf("%s: %d label(s) left out (at most %d)", ref, parts.Dropped, MaxLabels))
		}
		if parts.Note != "" {
			res.Notes = append(res.Notes, parts.Note)
		}
	}
	a.mu.Unlock()
	if len(res.Created) > 0 {
		a.emit(real)
	}
	return res, nil
}

// SyncChange is an item a refresh changed.
type SyncChange struct {
	ID      string   `json:"id"`
	Ref     string   `json:"ref"`
	Changes []string `json:"changes"`
}

// SyncConflict is an item whose title both sides changed.
type SyncConflict struct {
	ID         string `json:"id"`
	Ref        string `json:"ref"`
	IssueTitle string `json:"issueTitle"`
}

// ItemError is an item a refresh could not handle, and why.
type ItemError struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// RefreshResult is what Refresh from Issues did.
type RefreshResult struct {
	Checked   int            `json:"checked"`
	Updated   []SyncChange   `json:"updated"`
	Conflicts []SyncConflict `json:"conflicts"`
	Notes     []string       `json:"notes"`
	Errors    []ItemError    `json:"errors"`
}

// conflictsOf are the conflicts the last refresh found in folder (they
// last until the next refresh). Callers hold mu.
func (a *API) conflictsOf(folder string) map[string]string {
	if a.conflicts == nil {
		a.conflicts = map[string]map[string]string{}
	}
	if a.conflicts[folder] == nil {
		a.conflicts[folder] = map[string]string{}
	}
	return a.conflicts[folder]
}

// RefreshIssues updates the project's linked items from their issues
// (title, closed state) by SyncItem's rule. It never runs by itself.
func (a *API) RefreshIssues(folder string) (RefreshResult, error) {
	real, c, tr, err := a.issueProject(folder)
	if err != nil {
		return RefreshResult{}, err
	}
	l, err := Load(real)
	if err != nil {
		return RefreshResult{}, err
	}
	problems := issueProblems(l.Items, tr.Sources(c), tr.Host())
	res := RefreshResult{Updated: []SyncChange{}, Conflicts: []SyncConflict{}, Notes: []string{}, Errors: []ItemError{}}
	var refs []IssueRef
	ids := map[string]string{} // ref key → item id
	for _, it := range l.Items {
		if it.Issue.IsZero() {
			continue
		}
		if p, bad := problems[it.ID]; bad {
			res.Errors = append(res.Errors, ItemError{ID: it.ID, Reason: p})
			continue
		}
		refs = append(refs, it.Issue)
		ids[it.Issue.key()] = it.ID
	}
	ctx, cancel := a.ctx(issueTimeout)
	defer cancel()
	got := fetchIssues(ctx, tr, refs)
	for _, f := range got {
		if f.err != nil && trackerDown(f.err) {
			return RefreshResult{}, f.err
		}
	}
	moved := false
	a.mu.Lock()
	conflicts := a.conflictsOf(real)
	for _, f := range got {
		id := ids[f.ref.key()]
		res.Checked++
		switch {
		case f.err != nil && trackerMiss(f.err):
			res.Notes = append(res.Notes, fmt.Sprintf("%s %s", f.ref, f.err))
			continue
		case f.err != nil:
			res.Errors = append(res.Errors, ItemError{ID: id, Reason: fmt.Sprintf("%s: %s", f.ref, f.err)})
			continue
		}
		data, file, err := ReadItemFile(real, id)
		if err != nil {
			res.Errors = append(res.Errors, ItemError{ID: id, Reason: describe(err)})
			continue
		}
		it, err := ParseItem(id, data, c)
		if err != nil || it.Issue.key() != f.ref.key() {
			res.Errors = append(res.Errors, ItemError{ID: id, Reason: "the file changed while Flint was reading the issue: refresh again"})
			continue
		}
		r := SyncItem(it, f.issue.Title, f.issue.State, f.issue.Reason)
		if r.Conflict != "" {
			conflicts[id] = r.Conflict
			res.Conflicts = append(res.Conflicts, SyncConflict{ID: id, Ref: f.ref.String(), IssueTitle: r.Conflict})
		} else {
			delete(conflicts, id)
		}
		if r.Note != "" {
			res.Notes = append(res.Notes, r.Note)
		}
		if len(r.Fields) == 0 {
			continue
		}
		if err := a.rewriteItem(real, id, file, data, r.Fields); err != nil {
			res.Errors = append(res.Errors, ItemError{ID: id, Reason: err.Error()})
			continue
		}
		if len(r.Updated) > 0 {
			res.Updated = append(res.Updated, SyncChange{ID: id, Ref: f.ref.String(), Changes: r.Updated})
			moved = moved || slices.Contains(r.Updated, "status")
		}
	}
	a.mu.Unlock()
	a.emit(real)
	if moved {
		a.kickStarter()
	}
	return res, nil
}

// rewriteItem writes fields into item id's file (read as data from file),
// unless it changed meanwhile, and moves a waiting start's hash along: it
// is Flint's own change, not one to confirm. Callers hold mu.
func (a *API) rewriteItem(folder, id, file string, data []byte, fields []prompts.Field) error {
	out, err := SetFields(data, fields)
	if err != nil {
		return fmt.Errorf("%s: %w", itemPath(id), err)
	}
	info, err := os.Stat(file)
	if err != nil {
		return err
	}
	changed := func() bool {
		if a.beforeCompare != nil {
			a.beforeCompare()
		}
		now, err := readRegular(file)
		return err != nil || !bytes.Equal(now, data)
	}
	if err := replaceFile(file, out, info.Mode().Perm(), changed); err != nil {
		if errors.Is(err, errChanged) {
			return fmt.Errorf("%s changed while Flint was writing it: try again", itemPath(id))
		}
		return err
	}
	a.rehashWaiting(folder, id, data, out)
	return nil
}

// linkedItem loads item id of a project and checks its link.
func linkedItem(real string, c Config, tr Tracker, id string) (Item, error) {
	if !prompts.ValidName(id) {
		return Item{}, errors.New("invalid item id")
	}
	l, err := Load(real)
	if err != nil {
		return Item{}, err
	}
	i := slices.IndexFunc(l.Items, func(it Item) bool { return it.ID == id })
	if i < 0 {
		return Item{}, fmt.Errorf("the project has no item %s (or its file has a problem)", id)
	}
	it := l.Items[i]
	if it.Issue.IsZero() {
		return Item{}, fmt.Errorf("%s is not linked to an issue", id)
	}
	if p, bad := issueProblems(l.Items, tr.Sources(c), tr.Host())[id]; bad {
		return Item{}, errors.New(p)
	}
	return it, nil
}

// TakeIssueTitle gives item id its issue's title (Use Issue Title, after a
// conflict) and a new sync base.
func (a *API) TakeIssueTitle(folder, id string) (ItemView, error) {
	real, c, tr, err := a.issueProject(folder)
	if err != nil {
		return ItemView{}, err
	}
	it, err := linkedItem(real, c, tr, id)
	if err != nil {
		return ItemView{}, err
	}
	ctx, cancel := a.ctx(issueTimeout)
	defer cancel()
	is, err := tr.Issue(ctx, it.Issue)
	if err != nil {
		if trackerMiss(err) {
			return ItemView{}, fmt.Errorf("%s %w", it.Issue, err)
		}
		return ItemView{}, err
	}
	title := cleanTitle(is.Title, it.Issue.ID)
	a.mu.Lock()
	defer a.mu.Unlock()
	data, file, err := ReadItemFile(real, id)
	if err != nil {
		return ItemView{}, err
	}
	cur, err := ParseItem(id, data, c)
	if err != nil || cur.Issue.key() != it.Issue.key() {
		return ItemView{}, fmt.Errorf("%s changed while Flint was reading the issue: try again", itemPath(id))
	}
	base := syncBase{State: issueState(is.State), Hash: titleHash(title), OK: true}
	if err := a.rewriteItem(real, id, file, data, []prompts.Field{{Key: "title", Value: title}, {Key: "issue-sync", Value: base.String()}}); err != nil {
		return ItemView{}, err
	}
	delete(a.conflictsOf(real), id)
	cur.Title, cur.IssueSync = title, base
	a.emit(real)
	return itemView(real, cur, a.links()[real][id], nil), nil
}

// ReportResult is what Report to Issue… did.
type ReportResult struct {
	Cancelled bool `json:"cancelled"`
	Commented bool `json:"commented"`
	Closed    bool `json:"closed"`
	// Warning says what failed after the comment was posted.
	Warning string `json:"warning"`
}

// The buttons of the report's question (Host.Choose adds Cancel).
const (
	btnClose   = "Comment and Close"
	btnComment = "Comment"
)

func (a *API) reported() reports {
	rs := reports{}
	_ = a.host.LoadState(stateReported, &rs)
	if rs == nil {
		rs = reports{}
	}
	return rs
}

// reportWork is the delivered work of item id not reported yet. Callers
// hold mu.
func (a *API) reportWork(ctx context.Context, real, id string, tr Tracker) []delivery {
	ls := a.links()[real][id]
	v := itemView(real, Item{ID: id}, ls, a.host.AgentTasks(ctx, taskIDs(map[string][]Link{id: ls})))
	return unreported(deliveredWork(v.Tasks, tr.LinkOK), a.reported()[real][id])
}

// ReportToIssue comments on the issue of item id with the item's delivered
// work, and closes it when the user chooses so, after a native question
// that shows the issue and the exact comment. Off unless
// projectIssues.writeBack is on; never in the background, never for an
// agent.
func (a *API) ReportToIssue(folder, id string) (ReportResult, error) {
	if !a.issueSettings().WriteBack {
		return ReportResult{}, errors.New("switch on Report to issues in Settings ▸ Projects first")
	}
	real, c, tr, err := a.issueProject(folder)
	if err != nil {
		return ReportResult{}, err
	}
	it, err := linkedItem(real, c, tr, id)
	if err != nil {
		return ReportResult{}, err
	}
	if it.Status != StatusDone {
		return ReportResult{}, fmt.Errorf("%s is %s: report when it is done", id, it.Status)
	}
	ctx, cancel := a.ctx(issueTimeout)
	defer cancel()
	a.mu.Lock()
	work := a.reportWork(ctx, real, id, tr)
	a.mu.Unlock()
	if len(work) == 0 {
		return ReportResult{}, fmt.Errorf("%s has no merged work or pull request that was not reported yet", id)
	}
	is, err := tr.Issue(ctx, it.Issue)
	if err != nil {
		if trackerMiss(err) {
			return ReportResult{}, fmt.Errorf("%s %w", it.Issue, err)
		}
		return ReportResult{}, err
	}
	comment := reportComment(id, work)
	buttons := []string{btnClose, btnComment}
	if is.State == issueClosed {
		buttons = []string{btnComment}
	}
	msg := fmt.Sprintf("%s: %s\n%s (%s)\n\nFlint will post this comment on %s as you:\n\n%s",
		it.Issue, cleanTitle(is.Title, it.Issue.ID), is.URL, issueState(is.State), tr.Name(), comment)
	choice := a.host.Choose("Report to Issue", msg, buttons)
	if choice != btnClose && choice != btnComment {
		return ReportResult{Cancelled: true}, nil
	}
	if err := tr.Comment(ctx, it.Issue, comment); err != nil {
		return ReportResult{}, err
	}
	res := ReportResult{Commented: true}
	a.mu.Lock()
	rs := a.reported()
	rs.remember(real, id, work, time.Now())
	rs.pruneProjects(func(f string) bool { return slices.Contains(a.knownSet(), f) })
	err = a.host.SaveState(stateReported, rs)
	a.mu.Unlock()
	if err != nil {
		res.Warning = "commented, but Flint could not remember it: " + err.Error()
	}
	if choice == btnClose {
		if err := tr.Close(ctx, it.Issue); err != nil {
			res.Warning = "commented, but closing failed: " + err.Error()
		} else {
			res.Closed = true
		}
	}
	a.emit(real)
	return res, nil
}

// OpenIssue opens the issue of item id in the browser; the URL is built in
// Go from the reference and the configured host.
func (a *API) OpenIssue(folder, id string) error {
	real, _, err := a.known(folder)
	if err != nil {
		return err
	}
	c, err := LoadConfig(real)
	if err != nil {
		return err
	}
	tr, err := trackerFor(a.host, providerGitHub)
	if err != nil {
		return err
	}
	it, err := linkedItem(real, c, tr, id)
	if err != nil {
		return err
	}
	u, err := tr.IssueURL(it.Issue)
	if err != nil {
		return err
	}
	return a.host.OpenURL(u)
}

// issueViews fills in the issue links of a loaded project's items: their
// problems, the last refresh's conflicts and whether a report applies.
// Callers hold mu.
func (a *API) issueViews(ctx context.Context, real string, c Config, items []Item, views []ItemView) []Problem {
	if !slices.ContainsFunc(items, func(it Item) bool { return !it.Issue.IsZero() }) {
		return nil
	}
	var problems map[string]string
	tr, err := trackerFor(a.host, providerGitHub)
	if err == nil {
		problems = issueProblems(items, tr.Sources(c), tr.Host())
	}
	writeBack := a.issueSettings().WriteBack && a.host.Trusted(real) && err == nil
	conflicts := a.conflictsOf(real)
	reported := a.reported()[real]
	var out []Problem
	for i := range views {
		v := views[i].Issue
		if v == nil {
			continue
		}
		v.Problem, v.Conflict = problems[views[i].ID], conflicts[views[i].ID]
		if err != nil {
			v.Problem = err.Error()
		}
		if v.Problem != "" {
			out = append(out, Problem{File: itemPath(views[i].ID), Reason: v.Problem})
		} else if writeBack && views[i].Status == StatusDone {
			v.Report = len(unreported(deliveredWork(views[i].Tasks, tr.LinkOK), reported[views[i].ID])) > 0
		}
	}
	return out
}
