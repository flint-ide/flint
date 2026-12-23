// Package agentblame remembers which agent chat made a commit
// (docs/design/agent-blame.md), so git blame can say more than the commit's
// author: the chat, its agent task or workflow step, and the prompt. It
// records only commits Flint saw being made while a chat's command ran, and
// never reads who made a commit from the commit. The window's half is
// frontend/src/features/agentblame.
package agentblame

import (
	"context"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"

	"flint/internal/feature"
	"flint/internal/settings"
)

// Module declares the feature (listed in package main's features.go).
var Module = feature.Module{
	ID:       "agentblame",
	Settings: []settings.AnySection{Section},
	New: func(h feature.Host) feature.Instance {
		s := &store{dir: filepath.Join(h.ConfigDir(), "agent-commits")}
		o := newObserver(h, s)
		api := &API{host: h, store: s}
		return feature.Instance{
			Services:     []application.Service{application.NewService(api)},
			Start:        func(ctx context.Context) { go o.run(ctx) },
			ChatEvent:    o.chatEvent,
			Committed:    o.committed,
			CLI:          api.commands(),
			AgentCommits: api.agentCommits,
		}
	},
}
