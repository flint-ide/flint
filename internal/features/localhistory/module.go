// Package localhistory is local file history (docs/design/local-history.md):
// it records the project's files as they change, on this computer only, and
// gives earlier versions back. The store is internal/filehistory; the
// frontend half is frontend/src/features/localhistory.
package localhistory

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"flint/internal/feature"
	"flint/internal/settings"
)

// Module declares the feature (listed in package main's features.go).
var Module = feature.Module{
	ID:       "localhistory",
	Settings: []settings.AnySection{Section},
	New: func(h feature.Host) feature.Instance {
		r := newRecorder(h)
		api := &API{r: r}
		return feature.Instance{
			Services: []application.Service{application.NewService(api)},
			Start: func(ctx context.Context) {
				r.rootsChanged()
				go r.run(ctx)
			},
			RootsChanged:    r.rootsChanged,
			SettingsChanged: r.settingsChanged,
			FilesChanged:    r.filesChanged,
			FileWrites:      r.fileWrites,
			ChatEvent:       r.chatEvent,
			CLI:             api.commands(),
		}
	},
}
