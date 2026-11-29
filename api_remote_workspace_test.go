package main

import (
	"errors"
	"strings"
	"testing"

	"flint/internal/remote"
	"flint/internal/settings"
)

func idleWorkspaceAPI(t *testing.T) *RemoteWorkspaceAPI {
	t.Helper()
	a := &App{}
	a.remote = remote.NewHub(remote.HubConfig{Version: "t"})
	a.remote.SetMachines([]settings.Machine{{ID: "box", Target: "me@box", Command: "flint"}})
	t.Cleanup(a.remote.Detach)
	return &RemoteWorkspaceAPI{app: a}
}

// Every binding checks its arguments in Go before anything is sent, and
// nothing is sent while no link is open: a value that could be taken for an
// option, a bad id or a text over the limit never reaches a command line.
func TestRemoteWorkspaceBindingsValidateArguments(t *testing.T) {
	w := idleWorkspaceAPI(t)
	big := strings.Repeat("x", maxRemoteText+1)
	for name, call := range map[string]func() error{
		"run id as an option":    func() error { _, err := w.Run("box", "/f", "--folder"); return err },
		"run id with a space":    func() error { _, err := w.Retry("box", "/f", "a b"); return err },
		"empty run id":           func() error { _, err := w.Approve("box", "/f", ""); return err },
		"log step as an option":  func() error { _, err := w.RunLog("box", "/f", "abc", "--attempt", 0); return err },
		"log attempt negative":   func() error { _, err := w.RunLog("box", "/f", "abc", "step", -1); return err },
		"send-back step":         func() error { _, err := w.SendBack("box", "/f", "abc", "-x", "n"); return err },
		"send-back note too big": func() error { _, err := w.SendBack("box", "/f", "abc", "step", big); return err },
		"workflow as an option":  func() error { _, err := w.StartRun("box", "/f", "--json", "t", ""); return err },
		"empty task":             func() error { _, err := w.StartRun("box", "/f", "ship", "  ", ""); return err },
		"task too big":           func() error { _, err := w.StartRun("box", "/f", "ship", big, ""); return err },
		"agent as an option":     func() error { _, err := w.StartRun("box", "/f", "ship", "t", "--x"); return err },
		"task description":       func() error { _, err := w.NewTask("box", "/f", "", ""); return err },
		"task agent":             func() error { _, err := w.NewTask("box", "/f", "d", "a b"); return err },
		"task id":                func() error { return w.StopTask("box", "/f", "-1") },
		"chat id":                func() error { _, err := w.ChatEvents("box", "/f", "--json", 0); return err },
		"message chat":           func() error { return w.SendMessage("box", "/f", "a b", "hi") },
		"message empty":          func() error { return w.SendMessage("box", "/f", "abcdefgh", "") },
		"message too big":        func() error { return w.SendMessage("box", "/f", "abcdefgh", big) },
		"stop chat":              func() error { return w.StopChat("box", "/f", "") },
		"allow chat":             func() error { return w.Allow("box", "/f", "-a", "req") },
		"allow request":          func() error { return w.Allow("box", "/f", "abcdefgh", "r r") },
		"deny request":           func() error { return w.Deny("box", "/f", "abcdefgh", "") },
		"unknown machine":        func() error { _, err := w.Runs("nope", "/f"); return err },
		"machine as an option":   func() error { _, err := w.Runs("--x", "/f"); return err },
	} {
		err := call()
		if err == nil {
			t.Errorf("%s was accepted", name)
			continue
		}
		if errors.Is(err, remote.ErrNotConnected) {
			t.Errorf("%s got as far as the connection: %v", name, err)
		}
	}
	// Valid arguments reach the link and find none open: nothing is queued.
	if _, err := w.Runs("box", "/f"); !errors.Is(err, remote.ErrNotConnected) {
		t.Errorf("Runs with no link = %v", err)
	}
	if err := w.StopChat("box", "/f", "abcdefgh"); !errors.Is(err, remote.ErrNotConnected) {
		t.Errorf("StopChat with no link = %v", err)
	}
	if info, err := w.Info("box"); err != nil || info.Status.State != remote.StateIdle || len(info.Folders) != 0 || info.Name != "box" {
		t.Errorf("Info with no link = %+v, %v", info, err)
	}
	if st := w.Status("box"); st.State != remote.StateIdle {
		t.Errorf("Status = %+v", st)
	}
	if err := w.Disconnect("nope"); err == nil {
		t.Error("Disconnect of an unknown machine")
	}
	if steps := w.InstallSteps(); len(steps.Steps) == 0 {
		t.Error("no install steps")
	}
}

func TestRemoteWorkspaceWithoutAHubSaysSo(t *testing.T) {
	w := &RemoteWorkspaceAPI{app: &App{}}
	if _, err := w.Open("box"); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Errorf("Open = %v", err)
	}
	if _, err := w.Runs("box", "/f"); err == nil {
		t.Error("Runs without a hub")
	}
	if err := w.Disconnect("box"); err == nil {
		t.Error("Disconnect without a hub")
	}
	if st := w.Status("box"); st.State != remote.StateIdle {
		t.Errorf("Status = %+v", st)
	}
}
