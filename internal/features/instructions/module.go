// Package instructions is the check of the files that instruct coding agents
// (CLAUDE.md, AGENTS.md …; internal/instructions, docs/design/instruction-check.md):
// marks in the editor, a list in Settings ▸ Agent Context and `flint file
// instructions`. The window's half is frontend/src/features/instructions.
package instructions

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"flint/internal/feature"
)

// Module declares the feature (listed in package main's features.go).
var Module = feature.Module{
	ID: "instructions",
	New: func(h feature.Host) feature.Instance {
		api := &API{host: h}
		return feature.Instance{
			Services: []application.Service{application.NewService(api)},
			CLI:      api.commands(),
		}
	},
}
