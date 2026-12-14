//go:build !headless && !gio

package main

import (
	"testing"

	"flint/internal/feature"
	"flint/internal/lsp"
	"flint/internal/settings"
)

// Every service, Flint's own and every feature module's, is bound to Wails
// by wailsService: one without a case would be missing from the bindings
// and stop the app at start.
func TestWailsServicesBindEveryService(t *testing.T) {
	t.Setenv("FLINT_CONFIG_DIR", t.TempDir())
	a := &App{lsp: lsp.NewManager(), settings: settings.Default()}
	a.features = feature.New(features, featureHost{a})
	values := a.services()
	// Every module, switched on or not.
	for _, m := range features {
		if m.New != nil {
			values = append(values, m.New(featureHost{a}).Services...)
		}
	}
	bound, err := wailsServices(values)
	if err != nil {
		t.Fatal(err)
	}
	if len(bound) != len(values) {
		t.Fatalf("%d services bound of %d", len(bound), len(values))
	}
	for i, s := range bound {
		if s.Instance() != values[i] {
			t.Errorf("service %d is %T, want %T: the order changed", i, s.Instance(), values[i])
		}
	}
	if _, err := wailsService(&struct{}{}); err == nil {
		t.Error("an unknown service was bound")
	}
}
