//go:build unix

package host

import (
	"errors"
	"strings"
	"testing"
)

// Where the system refuses to run agents, workflows and extension programs
// (Windows today), an extension's program does not start; the extension
// itself stays installed, so its declarative contributions still load.
func TestProgramNotStartedWhereRefused(t *testing.T) {
	f := setup(t, nil)
	refusal := errors.New("no programs here")
	old := checkUnconfined
	checkUnconfined = func() error { return refusal }
	t.Cleanup(func() { checkUnconfined = old })

	if err := f.exec(t, "status", nil); err == nil || !strings.Contains(err.Error(), refusal.Error()) {
		t.Errorf("Execute error = %v, want the refusal", err)
	}
	if got := len(f.h.List()); got != 1 {
		t.Errorf("List has %d extensions, want the installed one", got)
	}
	if s := f.state(); s == StateRunning {
		t.Errorf("state = %s: the program is running", s)
	}
}
