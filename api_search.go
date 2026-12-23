package main

import (
	"context"
	"errors"
	"path/filepath"
	"sync"

	"flint/internal/search"
)

// Events emitted while a search runs.
const (
	eventSearchBatch = "search:batch"
	eventSearchDone  = "search:done"
)

// SearchBatch carries matches for one running search.
type SearchBatch struct {
	ID      string         `json:"id"`
	Matches []search.Match `json:"matches"`
}

// SearchDone reports the end of a search.
type SearchDone struct {
	ID      string         `json:"id"`
	Summary search.Summary `json:"summary"`
	Error   string         `json:"error"`
}

// SearchAPI runs one project search at a time, streaming results as events.
type SearchAPI struct {
	app *App

	mu     sync.Mutex
	cancel context.CancelFunc

	undo search.UndoSlot // the last replace, for "Undo replace"
}

// Replace replaces the matches of opts on the selected lines (see
// search.Replacer.Apply) and keeps the previous contents for UndoReplace.
func (s *SearchAPI) Replace(opts search.Options, targets []search.ReplaceTarget) (search.ReplaceResult, error) {
	r, err := search.NewReplacer(opts, opts.Replace)
	if err != nil {
		return search.ReplaceResult{}, err
	}
	paths := make([]string, len(targets))
	for i, t := range targets {
		paths[i] = filepath.Join(t.Root, filepath.FromSlash(t.Path))
	}
	defer s.app.features.FileWrites(fileWrites("replace", paths)...)()
	res, undo := r.Apply(targets)
	s.undo.Set(undo)
	return res, nil
}

// UndoReplace restores the files the last Replace changed, except ones edited
// since; it returns how many were restored and the paths skipped.
func (s *SearchAPI) UndoReplace() (UndoResult, error) {
	u := s.undo.Take()
	if u == nil {
		return UndoResult{}, errors.New("nothing to undo")
	}
	defer s.app.features.FileWrites(fileWrites("replace", u.Paths())...)()
	n, skipped := u.Restore()
	if skipped == nil {
		skipped = []string{}
	}
	return UndoResult{Restored: n, Skipped: skipped}, nil
}

// UndoResult reports an UndoReplace.
type UndoResult struct {
	Restored int      `json:"restored"`
	Skipped  []string `json:"skipped"`
}

// Start cancels any running search and starts a new one over the given workspace
// folders. The caller picks the id so it can match events that may arrive before
// this call returns. Results arrive as "search:batch" events followed by one
// "search:done"; every match names its folder.
func (s *SearchAPI) Start(id string, roots []string, opts search.Options) {
	ctx, cancel := context.WithCancel(s.app.ctx)

	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.cancel = cancel
	s.mu.Unlock()

	go func() {
		defer cancel()
		sum, err := search.RunRoots(ctx, roots, opts, func(matches []search.Match) {
			if ctx.Err() == nil {
				s.app.emit(eventSearchBatch, SearchBatch{ID: id, Matches: matches})
			}
		})
		done := SearchDone{ID: id, Summary: sum}
		if err != nil && ctx.Err() == nil {
			done.Error = err.Error()
		}
		s.app.emit(eventSearchDone, done)
	}()
}

// Cancel stops the running search, if any.
func (s *SearchAPI) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
}
