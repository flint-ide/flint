package cli

import (
	"strings"
	"testing"
)

func TestHelpOpenUsage(t *testing.T) {
	prev := OpenUsage
	t.Cleanup(func() { OpenUsage = prev })
	r, err := NewRegistry(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ usage, want, not string }{
		{prev, "\n       flint [folder]   open a folder in Flint\n", "daemon"},
		{"flint daemon <folder>…   run Flint for folders", "\n       flint daemon <folder>…   run Flint for folders\n", "[folder]"},
	} {
		OpenUsage = tc.usage
		help := r.Help()
		if !strings.Contains(help, tc.want) || strings.Contains(help, tc.not) {
			t.Errorf("Help() with OpenUsage %q:\n%s", tc.usage, help)
		}
	}
}
