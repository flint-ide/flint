//go:build unix

package remote

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"flint/internal/remoteproto"
	"flint/internal/settings"
)

type wsHub struct {
	*env
	hub      *Hub
	mu       sync.Mutex
	dialogs  [][]string
	kinds    []string
	answer   bool
	statuses []WorkspaceStatus
	changed  []string
}

func newWsHub(t *testing.T) *wsHub {
	t.Helper()
	w := &wsHub{env: newDaemonEnv(t), answer: true}
	w.hub = NewHub(HubConfig{
		Version: "test",
		Confirm: func(_ settings.Machine, kind string, argv []string) bool {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.kinds = append(w.kinds, kind)
			w.dialogs = append(w.dialogs, argv)
			return w.answer
		},
		OnWorkspaceStatus: func(st WorkspaceStatus) { w.mu.Lock(); w.statuses = append(w.statuses, st); w.mu.Unlock() },
		OnChanged: func(machine string, c remoteproto.Changed) {
			w.mu.Lock()
			w.changed = append(w.changed, machine)
			w.mu.Unlock()
		},
		ConfirmQuestion: func(context.Context, settings.Machine, remoteproto.ConfirmParams) bool { return true },
	})
	w.hub.SetMachines([]settings.Machine{testMachine()})
	t.Cleanup(w.hub.Detach)
	return w
}

func TestHubOpensAWorkspaceAfterTheFirstUseDialog(t *testing.T) {
	w := newWsHub(t)
	want, _ := DaemonArgv(testMachine())

	// Declined: no ssh runs, and the refusal is shown.
	w.answer = false
	if _, err := w.hub.OpenWorkspace("box"); !errors.Is(err, ErrNotConfirmed) {
		t.Fatalf("declined = %v", err)
	}
	if len(w.pids()) != 0 {
		t.Fatal("ssh ran although the user declined")
	}
	// Accepted: the dialog showed the exact command, once.
	w.answer = true
	l, err := w.hub.OpenWorkspace("box")
	if err != nil {
		t.Fatal(err)
	}
	if l.Status().State != StateConnected {
		t.Errorf("status = %+v", l.Status())
	}
	if len(w.dialogs) != 2 || w.kinds[1] != ConfirmWorkspace || !slices.Equal(w.dialogs[1], want) {
		t.Errorf("dialogs %q kinds %q, want %q", w.dialogs, w.kinds, want)
	}
	if again, err := w.hub.OpenWorkspace("box"); err != nil || again != l || len(w.dialogs) != 2 {
		t.Errorf("a second open asked again or made a new link: %v", err)
	}
	if got, err := w.hub.Workspace("box"); err != nil || got != l {
		t.Errorf("Workspace = %v, %v", got, err)
	}
	if st := w.hub.WorkspaceStatuses(); len(st) != 1 || st[0].ID != "box" || st[0].State != StateConnected || st[0].Version != "remote-9" || st[0].Name != "box" {
		t.Errorf("statuses = %+v", st)
	}
	if _, err := w.hub.OpenWorkspace("nope"); !errors.Is(err, ErrUnknownMachine) {
		t.Errorf("an unknown machine = %v", err)
	}
	if _, err := w.hub.Workspace("nope"); !errors.Is(err, ErrUnknownMachine) {
		t.Errorf("an unknown machine = %v", err)
	}
}

func TestHubWorkspaceRetryAfterAFailure(t *testing.T) {
	w := newWsHub(t)
	w.setMode("nodaemon")
	l, err := w.hub.OpenWorkspace("box")
	var de *DaemonError
	if !errors.As(err, &de) || de.Kind != KindNoDaemon || l == nil {
		t.Fatalf("open = %v, %v", l, err)
	}
	if st := w.hub.WorkspaceStatuses(); len(st) != 1 || st[0].State != StateFailed || st[0].Kind != KindNoDaemon {
		t.Errorf("statuses = %+v", st)
	}
	// The user started the daemon and presses Retry: the same link, no second dialog.
	w.setMode("")
	l2, err := w.hub.OpenWorkspace("box")
	if err != nil || l2 != l || l.Status().State != StateConnected || len(w.dialogs) != 1 {
		t.Fatalf("retry = %v (same link %v, dialogs %d)", err, l2 == l, len(w.dialogs))
	}
}

func TestHubClosesWorkspacesWhenTheMachineChanges(t *testing.T) {
	w := newWsHub(t)
	l, err := w.hub.OpenWorkspace("box")
	if err != nil {
		t.Fatal(err)
	}
	// Only the label changed: the link stays.
	renamed := testMachine()
	renamed.Name = "Build box"
	w.hub.SetMachines([]settings.Machine{renamed})
	if l.Status().State != StateConnected {
		t.Fatal("a rename closed the link")
	}
	// The target changed: the link is closed and the dialog is asked again.
	moved := renamed
	moved.Target = "me@other.example"
	w.hub.SetMachines([]settings.Machine{moved})
	if l.Status().State != StateClosed {
		t.Errorf("link state after the machine changed: %s", l.Status().State)
	}
	if _, err := w.hub.Workspace("box"); !errors.Is(err, ErrNotConnected) {
		t.Errorf("Workspace after the change = %v", err)
	}
	l2, err := w.hub.OpenWorkspace("box")
	if err != nil || l2 == l || len(w.dialogs) != 2 {
		t.Fatalf("reopen = %v, dialogs %d", err, len(w.dialogs))
	}
	// Removed: closed.
	w.hub.SetMachines(nil)
	if l2.Status().State != StateClosed {
		t.Error("a removed machine's link stayed open")
	}
	w.noSSHLeft()
}

func TestHubCloseWorkspaceAndDetach(t *testing.T) {
	w := newWsHub(t)
	l, err := w.hub.OpenWorkspace("box")
	if err != nil {
		t.Fatal(err)
	}
	w.hub.CloseWorkspace("box")
	if l.Status().State != StateClosed {
		t.Error("CloseWorkspace left the link open")
	}
	l, err = w.hub.OpenWorkspace("box")
	if err != nil {
		t.Fatal(err)
	}
	w.hub.Detach()
	if l.Status().State != StateClosed {
		t.Error("Detach left the link open")
	}
	if _, err := w.hub.OpenWorkspace("box"); !errors.Is(err, ErrClosed) {
		t.Errorf("open after Detach = %v", err)
	}
	w.noSSHLeft()
}
