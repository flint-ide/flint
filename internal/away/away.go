// Package away keeps what a chat or a workflow run was like when the user
// stopped looking at it, to say in one line what happened since
// (docs/design/limits-and-progress.md). It counts and compares; no model is
// asked, and nothing is written.
package away

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"flint/internal/git"
	"flint/internal/progress"
	"flint/internal/usage"
)

const (
	// MinAway is how long the user must have looked elsewhere: what happened
	// in a shorter time they still remember.
	MinAway = time.Minute
	// maxLeft bounds the subjects remembered; each may hold the texts of
	// uncommitted files (git.WorkState).
	maxLeft = 16
	// maxFiles are the files named in Since.
	maxFiles = 20
	// readTimeout bounds reading the folders, once when the user leaves and
	// once when they are back.
	readTimeout = 30 * time.Second
)

// Since is what happened while the user did not look.
type Since struct {
	// From is when they stopped looking (unix milliseconds).
	From int64 `json:"from"`
	// Turns are the chat's turns that ended; Steps the run's steps.
	Turns int    `json:"turns"`
	Steps []Step `json:"steps"`
	// FileCount are the files whose content is another one now, whoever
	// changed them; Files the first of them. Uncounted: some lines are not in
	// Added and Deleted (a binary or large file, too many files).
	FileCount int    `json:"fileCount"`
	Files     []File `json:"files"`
	Added     int    `json:"added"`
	Deleted   int    `json:"deleted"`
	Uncounted bool   `json:"uncounted"`
	// Tests are the chat's commands that ran tests.
	Tests Tests `json:"tests"`
	// Questions wait for the user's answer now.
	Questions int `json:"questions"`
	// Tokens and CostUSD were used meanwhile; Estimated: the cost is not
	// only what the agent reported.
	Tokens    int64   `json:"tokens"`
	CostUSD   float64 `json:"costUsd"`
	Estimated bool    `json:"estimated"`
}

// File is a changed file; Counted is false when its lines are not known.
type File struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
	Counted bool   `json:"counted"`
}

// Step is a workflow step that ended.
type Step struct {
	Title  string `json:"title"`
	Failed bool   `json:"failed"`
}

// Tests is how many commands ran tests, and how the last one ended.
type Tests struct {
	Runs int `json:"runs"`
	// Failed: the last one; Names are the tests that failed in it.
	Failed bool     `json:"failed"`
	Names  []string `json:"names"`
}

// Left is one chat or run from the moment the user stopped looking at it.
type Left struct {
	at   time.Time
	used usage.Totals

	start sync.Once
	read  chan struct{} // closed when code is read; nil until it is asked for

	code map[string]git.WorkState // by folder; written before read closes

	mu    sync.Mutex
	turns int
	acted bool // a tool call ended: the changed files may be its work
	tests Tests
}

// Leave starts to remember a subject whose usage so far is used.
func Leave(now time.Time, used usage.Totals) *Left {
	return &Left{at: now, used: used, code: map[string]git.WorkState{}}
}

// Read reads the folders' code in the background, the first time it is
// called: at once for a subject that works, with its next turn for another.
func (l *Left) Read(ctx context.Context, folders func(context.Context) []string) {
	l.start.Do(func() {
		done := make(chan struct{})
		l.mu.Lock()
		l.read = done
		l.mu.Unlock()
		go func() {
			defer close(done)
			ctx, cancel := context.WithTimeout(ctx, readTimeout)
			defer cancel()
			for _, dir := range folders(ctx) {
				repo, err := git.Open(ctx, dir)
				if err != nil {
					continue // not a repository: its files are not mentioned
				}
				if s, err := repo.WorkState(ctx, true); err == nil {
					l.code[dir] = s
				}
			}
		}()
	})
}

// Wait waits until the folders have been read; false when nobody asked for it
// or ctx ended first.
func (l *Left) Wait(ctx context.Context) bool {
	l.mu.Lock()
	read := l.read
	l.mu.Unlock()
	if read == nil {
		return false
	}
	select {
	case <-read:
		return true
	case <-ctx.Done():
		return false
	}
}

// TurnEnded counts a turn of the chat.
func (l *Left) TurnEnded() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.turns++
}

// Called counts a tool call of the chat that ended.
func (l *Left) Called(c progress.Call) {
	ran, failed, names := progress.TestRun(c)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.acted = true
	if ran {
		l.tests = Tests{Runs: l.tests.Runs + 1, Failed: failed, Names: names}
	}
}

// Since is what happened until now, with the usage now and the run's steps
// that ended; nil when nothing worth a line did.
func (l *Left) Since(ctx context.Context, now time.Time, used usage.Totals, steps []Step) *Since {
	if now.Sub(l.at) < MinAway {
		return nil
	}
	l.mu.Lock()
	out := &Since{From: l.at.UnixMilli(), Turns: l.turns, Steps: append([]Step{}, steps...), Tests: l.tests, Files: []File{}}
	acted := l.acted || len(steps) > 0
	l.mu.Unlock()
	if acted {
		ctx, cancel := context.WithTimeout(ctx, readTimeout)
		defer cancel()
		if l.Wait(ctx) {
			l.files(ctx, out)
		}
	}
	if out.Turns == 0 && len(out.Steps) == 0 && out.FileCount == 0 && out.Tests.Runs == 0 {
		return nil
	}
	if out.Tests.Names == nil {
		out.Tests.Names = []string{}
	}
	out.Tokens = max(used.Tokens()-l.used.Tokens(), 0)
	out.CostUSD = max(used.Spent()-l.used.Spent(), 0)
	out.Estimated = used.EstimatedUSD > 0
	return out
}

// files adds what changed in the folders; l.code has been read.
func (l *Left) files(ctx context.Context, out *Since) {
	for _, dir := range slices.Sorted(maps.Keys(l.code)) {
		repo, err := git.Open(ctx, dir)
		if err != nil {
			continue // the worktree is gone
		}
		changed, err := repo.ChangedSince(ctx, l.code[dir])
		if err != nil {
			continue
		}
		for _, f := range changed {
			out.FileCount++
			out.Added += f.Added
			out.Deleted += f.Deleted
			out.Uncounted = out.Uncounted || !f.Counted
			if len(out.Files) < maxFiles {
				out.Files = append(out.Files, File{Path: f.Path, Added: f.Added, Deleted: f.Deleted, Counted: f.Counted})
			}
		}
	}
}

// List holds what the user left, by id: the latest maxLeft. The zero value is
// ready.
type List struct {
	mu   sync.Mutex
	ids  []string // the oldest first
	left map[string]*Left
}

// Set remembers l as what id was.
func (s *List) Set(id string, l *Left) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.left == nil {
		s.left = map[string]*Left{}
	}
	s.drop(id)
	if len(s.ids) == maxLeft {
		s.drop(s.ids[0])
	}
	s.ids = append(s.ids, id)
	s.left[id] = l
}

// Get is what id was when the user left it, nil when they did not.
func (s *List) Get(id string) *Left {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.left[id]
}

// Take is Get and forgets it: the user is back, or id is gone.
func (s *List) Take(id string) *Left {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.left[id]
	s.drop(id)
	return l
}

func (s *List) drop(id string) {
	delete(s.left, id)
	s.ids = slices.DeleteFunc(s.ids, func(x string) bool { return x == id })
}
