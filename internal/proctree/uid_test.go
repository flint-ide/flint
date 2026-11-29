package proctree

import (
	"runtime"
	"testing"
)

func TestCurrentUID(t *testing.T) {
	if runtime.GOOS == "windows" && CurrentUID() != SameUser {
		t.Errorf("CurrentUID = %d, want SameUser", CurrentUID())
	}
}
