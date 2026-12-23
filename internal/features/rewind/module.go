// Package rewind goes back in an agent chat (docs/design/chat-rewind.md): it
// notes the chat's folders before each of its turns, knows from that what
// the turn changed, and brings files back to what they were before one of the
// user's messages, together with the conversation where the agent can. The
// frontend half is frontend/src/features/rewind.
package rewind

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"flint/internal/feature"
	"flint/internal/settings"
)

// Module declares the feature (listed in package main's features.go). It has
// no agent tool: going back is the user's.
var Module = feature.Module{
	ID:       "rewind",
	Settings: []settings.AnySection{Section},
	New: func(h feature.Host) feature.Instance {
		t := newTracker(h)
		api := &API{t: t}
		return feature.Instance{
			Services:     []application.Service{application.NewService(api)},
			Start:        func(ctx context.Context) { go t.run(ctx) },
			Close:        t.work.Wait,
			FileWrites:   t.fileWrites,
			ChatEvent:    t.chatEvent,
			TurnStarting: t.turnStarting,
			CLI:          api.commands(),
		}
	},
}
