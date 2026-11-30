package terminal

import (
	"runtime"
	"testing"
	"time"
)

func TestDefaultKillGrace(t *testing.T) {
	for goos, want := range map[string]time.Duration{
		"windows": time.Second,
		"linux":   5 * time.Second,
		"darwin":  5 * time.Second,
	} {
		if got := defaultKillGrace(goos); got != want {
			t.Errorf("defaultKillGrace(%s) = %v, want %v", goos, got, want)
		}
	}
	if got := NewManager(nil).killGrace; got != defaultKillGrace(runtime.GOOS) {
		t.Errorf("NewManager grace = %v", got)
	}
}
