//go:build unix

package vt_test

import (
	"os"
	"sync"
	"testing"
	"time"

	iterm "flint/internal/terminal"
	"flint/nativeui/terminal/vt"
)

// How a Screen connects to Flint's terminal backend (internal/terminal): the
// Manager pushes a session's output through Events.Output, takes input with
// Manager.Write and the size with Manager.Resize. The widget's OnResize
// would call Manager.Resize the same way.

// screens routes the Manager's events to one Screen per terminal id.
type screens struct {
	mu     sync.Mutex
	byID   map[string]*vt.Screen
	exited chan int
}

func (s *screens) Output(id string, data []byte) {
	s.mu.Lock()
	scr := s.byID[id]
	s.mu.Unlock()
	if scr != nil {
		_, _ = scr.Write(data) // the window's Invalidate would follow
	}
}
func (s *screens) Exited(_ string, code int)   { s.exited <- code }
func (s *screens) Title(string, iterm.Info)    {}
func (s *screens) AgentState(string, string)   {}
func (s *screens) add(id string, x *vt.Screen) { s.mu.Lock(); s.byID[id] = x; s.mu.Unlock() }

// managerInput is the Screen's input writer for terminal id.
type managerInput struct {
	m  *iterm.Manager
	id string
}

func (w managerInput) Write(p []byte) (int, error) {
	if err := w.m.Write(w.id, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

var _ iterm.Events = (*screens)(nil)

func TestManagerFeedsScreen(t *testing.T) {
	if f, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0); err != nil {
		t.Skipf("no pseudo-terminals here: %v", err)
	} else {
		_ = f.Close()
	}
	ev := &screens{byID: map[string]*vt.Screen{}, exited: make(chan int, 1)}
	m := iterm.NewManager(ev)
	const id = "t1"
	scr := vt.New(40, 5, managerInput{m, id}, vt.Options{})
	defer scr.Close()
	ev.add(id, scr)
	// The shell reads one line (sent through the Screen's input), prints it
	// in red and the size the pty was given.
	err := m.Start(id, iterm.Options{Cols: 40, Rows: 5, Shell: "/bin/sh",
		Args: []string{"-c", `read l; stty size; printf '\033[31m%s\033[0m\n' "$l"`}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(id)
	if scr.Resize(30, 4) {
		if err := m.Resize(id, 30, 4); err != nil {
			t.Fatal(err)
		}
	}
	scr.SendText("hello\r")
	select {
	case <-ev.exited:
	case <-time.After(10 * time.Second):
		t.Fatal("shell did not exit")
	}
	var lines []string
	for r := 0; r < scr.Rows(); r++ {
		lines = append(lines, scr.LineText(r))
	}
	want := []string{"hello", "4 30", "hello"}
	for i, w := range want {
		if i >= len(lines) || lines[i] != w {
			t.Fatalf("screen %q, want it to start with %q", lines, want)
		}
	}
	f := scr.Snapshot(nil)
	if c := f.Row(2 - f.Top)[0]; c.Fg != vt.IndexedColor(1) {
		t.Errorf("colour of the echoed line: %+v", c)
	}
}
