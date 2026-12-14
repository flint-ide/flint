package shell

import (
	"context"
	"fmt"
	"strings"
)

// BeforeQuit answers the backend's quit handshake (app:before-close, the
// web UI's store/quit.ts): with unsaved tabs of a kind that asks
// (TabKind.AskBeforeQuit), it asks first: Save All and Quit, Quit Without
// Saving, or Cancel (the native window's choice so far; the web UI offers
// Quit and discard, or Cancel). Then quit or cancel runs on a goroutine of
// its own (they call the backend). The question ends with ctx (Flint
// shutting down). Call it on the UI goroutine.
func (s *Shell) BeforeQuit(ctx context.Context, quit, cancel func()) {
	type unsaved struct {
		id    string
		title string
		saver Saver
	}
	var dirty []unsaved
	for _, id := range s.tabs.model.order {
		t := s.tabs.tabs[id]
		if !t.Dirty || !s.tabs.kinds[t.Kind].AskBeforeQuit {
			continue
		}
		sv, _ := t.Content.(Saver)
		dirty = append(dirty, unsaved{id, t.Title, sv})
	}
	if len(dirty) == 0 {
		go quit()
		return
	}
	names := make([]string, len(dirty))
	for i, d := range dirty {
		names[i] = d.title
	}
	msg := fmt.Sprintf("%d file(s) have unsaved changes: %s", len(dirty), strings.Join(names, ", "))
	go func() {
		switch s.Dialogs.Ask(ctx, "Quit Flint?", msg, []string{"Save All and Quit", "Quit Without Saving"}, "") {
		case 0:
			s.Post(func() {
				var saveNext func(i int)
				saveNext = func(i int) {
					if i == len(dirty) {
						go quit()
						return
					}
					if dirty[i].saver == nil {
						saveNext(i + 1)
						return
					}
					dirty[i].saver.Save(func(err error) {
						if err != nil {
							s.Toast("Not saved: "+err.Error(), ToastError)
							go cancel()
							return
						}
						saveNext(i + 1)
					})
				}
				saveNext(0)
			})
			s.Invalidate()
		case 1:
			quit()
		default:
			cancel()
		}
	}()
}
