// Package devcontainer is the Dev Containers feature: a project's container
// started and stopped at the user's word, terminals in it, and what the runs,
// tests and language servers ask to run there (docs/design/dev-containers.md).
// The engine is internal/devcontainer; the frontend half is
// frontend/src/features/devcontainer.
package devcontainer

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"flint/internal/devcontainer"
	"flint/internal/feature"
	"flint/internal/settings"
	"flint/internal/tools"
)

// ID is the feature's id, also its key under settings.json's features.enabled.
const ID = "devcontainer"

// Module declares the feature (listed in package main's features.go).
var Module = feature.Module{
	ID:       ID,
	Optional: true,
	Settings: []settings.AnySection{Section},
	State:    []string{stateKey},
	Tools: []tools.Tool{tools.Tool{
		ID: ID, Name: "Dev Container CLI", Group: tools.GroupInfra,
		Feature: "Dev containers: a project's tools in the container its repository describes",
		Install: devcontainer.InstallCLI, Docs: "guides/dev-containers.md#requirements",
	}.Find(devcontainer.DefaultCLI, "--version")},
	New: func(h feature.Host) feature.Instance {
		m := newManager(h)
		return feature.Instance{
			Services:     []application.Service{application.NewService(&API{m: m})},
			Start:        m.start,
			RootsChanged: m.rootsChanged,
			Close:        m.close,
			Container:    m.use,
			CLI:          m.cliCommands(),
		}
	},
}

// Settings are the programs Flint drives; "" is the default name on PATH.
type Settings struct {
	// CLI is the official Dev Container CLI, Docker is docker or podman.
	CLI    string `json:"cli"`
	Docker string `json:"docker"`
}

// Section is the "devContainers" key of settings.json.
var Section = &settings.Section[Settings]{
	Key:     "devContainers",
	Default: func() Settings { return Settings{} },
	Normalize: func(s Settings) Settings {
		return Settings{CLI: strings.TrimSpace(s.CLI), Docker: strings.TrimSpace(s.Docker)}
	},
	Check: func(s Settings) error {
		for _, p := range []string{s.CLI, s.Docker} {
			// A relative path would be the open folder's file.
			if strings.HasPrefix(p, "-") || strings.ContainsAny(p, "\x00\n") || strings.ContainsRune(p, '/') && !filepath.IsAbs(p) {
				return errors.New("dev container programs must be a name or an absolute path")
			}
		}
		return nil
	},
}
