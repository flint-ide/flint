package projects

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"flint/internal/github"
)

// Proposals (docs/design/project-issues.md, "Proposals"): the user names one
// label for a repository of a project, and Flint makes an item in todo from
// every open issue that carries it, once. Nothing starts: the item waits for
// Delegate as an imported one does. The label is kept in state.json, never in
// the project, whose files an agent or a pull could change.

// stateIssueWatches: the watched labels, per project folder.
const stateIssueWatches = "projectIssueWatches"

const (
	// maxWatches bounds the watched repositories of one project.
	maxWatches = 20
	// maxSeen bounds the issues a watch remembers.
	maxSeen = 1000
)

// issueWatch is one watched label.
type issueWatch struct {
	// Repo is the repository's name in the project, and Space where it was
	// ("acme/api") when the user chose the label: another address in the
	// project's file is not what they agreed to.
	Repo  string `json:"repo"`
	Space string `json:"space"`
	Label string `json:"label"`
	// Seen are the issues with the label that were proposed or were in the
	// project already, so deleting an item is final while the label stays.
	Seen []int `json:"seen,omitempty"`
}

// issueWatches are the watches of each project (folder → list).
type issueWatches map[string][]issueWatch

// watchLook is what the last look at a watch said.
type watchLook struct {
	at      time.Time
	problem string
}

func watchKey(folder, repo string) string { return folder + "\x00" + repo }

// IssueWatchView is a watched label as the UI shows it.
type IssueWatchView struct {
	Repo  string `json:"repo"`
	Label string `json:"label"`
	// Checked is when Flint last looked (RFC 3339; "" before the first look
	// since it started), and Problem why that did not work.
	Checked string `json:"checked"`
	Problem string `json:"problem"`
}

// watches reads the watched labels. Callers hold mu.
func (a *API) watches() issueWatches {
	w := issueWatches{}
	_ = a.host.LoadState(stateIssueWatches, &w)
	if w == nil {
		w = issueWatches{}
	}
	return w
}

func (a *API) watchViews(real string) []IssueWatchView {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []IssueWatchView{}
	for _, w := range a.watches()[real] {
		look := a.watchSaid[watchKey(real, w.Repo)]
		v := IssueWatchView{Repo: w.Repo, Label: w.Label, Problem: look.problem}
		if !look.at.IsZero() {
			v.Checked = look.at.UTC().Format(time.RFC3339)
		}
		out = append(out, v)
	}
	return out
}

// forgetWatches drops the watched labels of a closed project. Callers hold mu.
func (a *API) forgetWatches(folder string) error {
	ws := a.watches()
	if _, ok := ws[folder]; !ok {
		return nil
	}
	delete(ws, folder)
	return a.host.SaveState(stateIssueWatches, ws)
}

// WatchIssues makes Flint propose the open issues of the project's
// repository repo that carry label, replacing the label it had; "" stops it.
// It is the user's: agents have no tool for it and the command refuses them.
func (a *API) WatchIssues(folder, repo, label string) ([]IssueWatchView, error) {
	real, _, err := a.known(folder)
	if err != nil {
		return nil, err
	}
	next := issueWatch{Repo: repo, Label: label}
	if label != "" {
		if err := github.CheckLabel(label); err != nil {
			return nil, err
		}
		_, c, tr, err := a.issueProject(folder)
		if err != nil {
			return nil, err
		}
		src, err := a.source(c, tr, repo)
		if err != nil {
			return nil, err
		}
		next.Space = src.Space
	}
	a.mu.Lock()
	ws := a.watches()
	i := slices.IndexFunc(ws[real], func(w issueWatch) bool { return w.Repo == repo })
	switch {
	case label == "" && i < 0:
		a.mu.Unlock()
		return a.watchViews(real), nil
	case label == "":
		ws[real] = slices.Delete(ws[real], i, i+1)
	case i >= 0:
		if old := ws[real][i]; old.Space == next.Space && strings.EqualFold(old.Label, label) {
			next.Seen = old.Seen
		}
		ws[real][i] = next
	case len(ws[real]) >= maxWatches:
		a.mu.Unlock()
		return nil, fmt.Errorf("Flint proposes issues of at most %d repositories of a project", maxWatches)
	default:
		ws[real] = append(ws[real], next)
	}
	if len(ws[real]) == 0 {
		delete(ws, real)
	}
	err = a.host.SaveState(stateIssueWatches, ws)
	delete(a.watchSaid, watchKey(real, repo))
	a.mu.Unlock()
	if err != nil {
		return nil, err
	}
	a.kickProposer()
	return a.watchViews(real), nil
}

func (a *API) kickProposer() {
	select {
	case a.watchKick <- struct{}{}:
	default:
	}
}

// proposer looks at the watched labels every projectIssues.watchMinutes and
// when the user changed one. GitHub cannot call a desktop app, so there is no
// event for this; without a watched label it only waits.
func (a *API) proposer(ctx context.Context) {
	for {
		var due <-chan time.Time
		var timer *time.Timer
		if a.propose(ctx) {
			timer = time.NewTimer(time.Duration(a.issueSettings().WatchMinutes) * time.Minute)
			due = timer.C
		}
		select {
		case <-ctx.Done():
			return
		case <-a.watchKick:
		case <-due:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

// propose looks at every watched label of the open projects once; false when
// there is none.
func (a *API) propose(ctx context.Context) (watching bool) {
	a.mu.Lock()
	ws := a.watches()
	a.mu.Unlock()
	if len(ws) == 0 {
		return false
	}
	open := a.knownSet()
	for folder, list := range ws {
		if !slices.Contains(open, folder) {
			continue
		}
		for _, w := range list {
			watching = true
			lctx, cancel := context.WithTimeout(ctx, issueTimeout)
			created, err := a.proposeFrom(lctx, folder, w)
			cancel()
			if ctx.Err() != nil {
				return true
			}
			look := watchLook{at: time.Now()}
			if err != nil {
				look.problem = err.Error()
			}
			a.mu.Lock()
			if a.watchSaid == nil {
				a.watchSaid = map[string]watchLook{}
			}
			a.watchSaid[watchKey(folder, w.Repo)] = look
			a.mu.Unlock()
			if created > 0 {
				a.emit(folder)
			}
		}
	}
	return watching
}

// errWatchGone: the user changed the watch while Flint read the issues.
var errWatchGone = errors.New("the label was changed meanwhile")

// proposeFrom makes the items of one watch: one per issue with the label that
// is neither in the project nor was proposed before, oldest first, while at
// most projectIssues.maxResults items from the repository wait in todo.
func (a *API) proposeFrom(ctx context.Context, folder string, w issueWatch) (created int, err error) {
	real, c, tr, err := a.issueProject(folder)
	if err != nil {
		return 0, err
	}
	src, err := a.source(c, tr, w.Repo)
	if err != nil {
		return 0, err
	}
	if !strings.EqualFold(src.Space, w.Space) {
		return 0, fmt.Errorf("%s was %s when you chose the label and is %s now: choose it again", w.Repo, w.Space, src.Space)
	}
	issues, all, err := tr.Labeled(ctx, src, w.Label)
	if err != nil {
		return 0, err
	}
	seen := w.Seen
	if all { // forget the issues that lost the label or were closed
		seen = slices.DeleteFunc(slices.Clone(seen), func(n int) bool {
			return !slices.ContainsFunc(issues, func(is TrackerIssue) bool { return is.Ref.Number() == n })
		})
	}
	a.mu.Lock()
	linked := linkedIssues(real)
	a.mu.Unlock()
	l, err := Load(real)
	if err != nil {
		return 0, err
	}
	room := a.issueSettings().MaxResults
	for _, it := range l.Items {
		if it.Status == StatusTodo && strings.EqualFold(it.Issue.Space, src.Space) {
			room--
		}
	}
	slices.Reverse(issues)
	left := 0
	var failed error
	for _, is := range issues {
		n := is.Ref.Number()
		if slices.Contains(seen, n) {
			continue
		}
		if linked[is.Ref.key()] == "" {
			if created >= room {
				left++
				continue
			}
			if is, err = tr.Vouch(ctx, is, w.Label); err != nil {
				return created, err
			}
			if err := a.writeProposal(real, c, w, is); errors.Is(err, errWatchGone) {
				return created, err
			} else if err != nil {
				failed = err // one issue that can't be an item doesn't stop the others
				continue
			}
			created++
		}
		seen = append(seen, n)
		if err := a.saveSeen(real, w, seen); err != nil {
			return created, err
		}
	}
	if len(seen) != len(w.Seen) {
		if err := a.saveSeen(real, w, seen); err != nil {
			return created, err
		}
	}
	if failed != nil {
		return created, failed
	}
	if left > 0 {
		return created, fmt.Errorf("%d more issue%s with the label wait%s: delegate or remove some of the items in todo first", left, plural(left, "", "s"), plural(left, "s", ""))
	}
	return created, nil
}

// watchIndex is where the watch w is now, unless the user changed it.
// Callers hold mu.
func watchIndex(ws issueWatches, real string, w issueWatch) int {
	return slices.IndexFunc(ws[real], func(x issueWatch) bool { return x.Repo == w.Repo && x.Space == w.Space && x.Label == w.Label })
}

// writeProposal writes the item of issue is, if its watch is still there and
// no other item took the issue meanwhile.
func (a *API) writeProposal(real string, c Config, w issueWatch, is TrackerIssue) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if watchIndex(a.watches(), real, w) < 0 {
		return errWatchGone
	}
	if linkedIssues(real)[is.Ref.key()] != "" {
		return nil
	}
	_, err := a.writeNewItem(real, c, ItemID(cleanTitle(is.Title, is.Ref.ID)), func(id string) ([]byte, error) { return BuildIssueItemFile(id, w.Repo, is, c) })
	if err != nil {
		return fmt.Errorf("%s: %w", is.Ref, err)
	}
	return nil
}

// saveSeen keeps which issues of the watch w were handled (the newest ones,
// past maxSeen).
func (a *API) saveSeen(real string, w issueWatch, seen []int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	ws := a.watches()
	i := watchIndex(ws, real, w)
	if i < 0 {
		return errWatchGone
	}
	seen = slices.Sorted(slices.Values(seen))
	ws[real][i].Seen = seen[max(0, len(seen)-maxSeen):]
	return a.host.SaveState(stateIssueWatches, ws)
}
