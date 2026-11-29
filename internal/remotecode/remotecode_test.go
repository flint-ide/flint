//go:build unix

package remotecode

import (
	"fmt"
	"strings"
	"testing"

	"flint/internal/lsp"
)

func TestFailureSaysToTrustOnTheMachine(t *testing.T) {
	for name, err := range map[string]error{
		"debug":  fmt.Errorf("Debugging app is off in Restricted Mode, because Delve builds and runs this folder's code. %s, then try again.", UITrustHint),
		"server": fmt.Errorf("%w: gopls runs code. To get completion for Go, %s", lsp.ErrRestricted, lsp.UITrustAction),
	} {
		t.Run(name, func(t *testing.T) {
			msg := failure(err).Error()
			if !strings.Contains(msg, "flint daemon --trust") || strings.Contains(msg, "Trust Folder") || strings.Contains(msg, "banner") {
				t.Errorf("refusal %q must point at the machine's trust, not the desktop's", msg)
			}
		})
	}
}
