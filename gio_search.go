//go:build gio && !headless

package main

import (
	"flint/internal/fuzzy"
	"flint/internal/search"
	nativesearch "flint/nativeui/search"
)

// The search area (nativeui/search): the Search panel on SearchAPI, and Go
// to File on WorkspaceAPI.FindFiles.

func init() {
	registerGioArea(gioArea{name: "search", order: 20, install: func(env *gioAreaEnv) func() {
		s, ok := gioService[*SearchAPI](env)
		if !ok {
			return nil
		}
		ws, ok := gioService[*WorkspaceAPI](env)
		if !ok {
			return nil
		}
		nativesearch.Install(env.shell, gioSearch{s, ws})
		return nil // it searches when asked, and lists files when a folder opens
	}})
	gioEvent(eventSearchBatch, func(b SearchBatch) any { return nativesearch.Batch{ID: b.ID, Matches: b.Matches} })
	gioEvent(eventSearchDone, func(d SearchDone) any {
		return nativesearch.Done{ID: d.ID, Summary: d.Summary, Error: d.Error}
	})
}

// gioSearch is the area's Backend on SearchAPI and WorkspaceAPI.
type gioSearch struct {
	s  *SearchAPI
	ws *WorkspaceAPI
}

func (g gioSearch) Start(id string, roots []string, opts search.Options) { g.s.Start(id, roots, opts) }
func (g gioSearch) Cancel()                                              { g.s.Cancel() }
func (g gioSearch) Replace(opts search.Options, t []search.ReplaceTarget) (search.ReplaceResult, error) {
	return g.s.Replace(opts, t)
}

func (g gioSearch) UndoReplace() (nativesearch.UndoResult, error) {
	r, err := g.s.UndoReplace()
	return nativesearch.UndoResult{Restored: r.Restored, Skipped: r.Skipped}, err
}

func (g gioSearch) IndexFiles(root string) (int, error) { return g.ws.IndexFiles(root) }
func (g gioSearch) FindFiles(roots []string, q string, limit int) (fuzzy.Result, error) {
	return g.ws.FindFiles(roots, q, limit)
}

var _ nativesearch.Backend = gioSearch{}
