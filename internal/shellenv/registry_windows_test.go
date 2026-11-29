//go:build windows

package shellenv

import (
	"strings"
	"testing"
)

// The registry holds the system PATH, which names the system directory.
func TestRegistryPathHasSystemDirectory(t *testing.T) {
	got := registryPath()
	sys := strings.ToLower(systemDirectory())
	found := false
	for _, p := range strings.Split(got, ";") {
		if strings.EqualFold(strings.TrimRight(p, `\`), sys) {
			found = true
		}
	}
	if !found {
		t.Errorf("registry PATH %q does not contain %s", got, sys)
	}
}
