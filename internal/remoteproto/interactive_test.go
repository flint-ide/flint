package remoteproto

import (
	"strings"
	"testing"
)

func TestInteractive(t *testing.T) {
	for args, want := range map[string]bool{"run approve x": true, "chat allow c r": true, "run list": false, "chat show c": false, "run": false} {
		if got := Interactive(strings.Fields(args)); got != want {
			t.Errorf("Interactive(%q) = %v", args, got)
		}
	}
}
