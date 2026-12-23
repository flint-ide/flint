package devcontainer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/creack/pty"

	"flint/internal/devcontainer"
	"flint/internal/proctree"
	"flint/internal/terminal"
)

// API is bound to the frontend. Every method checks the folder and its trust
// itself.
type API struct{ m *manager }

// Status is a workspace folder's dev container.
type Status struct {
	// Configs are the folder's configurations; none: nothing is shown.
	Configs []devcontainer.Config `json:"configs"`
	// State is stopped, starting, running or stopping.
	State string `json:"state"`
	// Config is the configuration in use or last started ("" for none), Name
	// its name.
	Config string `json:"config"`
	Name   string `json:"name"`
	// Trusted: the folder is not in Restricted Mode.
	Trusted bool `json:"trusted"`
	// Run is the run tab of the last start, Error why it failed.
	Run   string `json:"run"`
	Error string `json:"error"`
	// While it runs: the project's folder in it, why only terminals run in
	// it ("" when everything does), what it has beyond a usual container,
	// whether its files changed since it was made, and a command line that
	// opens a shell in it.
	Folder   string   `json:"folder"`
	Unmapped string   `json:"unmapped"`
	Elevated []string `json:"elevated"`
	Changed  bool     `json:"changed"`
	Shell    string   `json:"shell"`
}

// Status describes root's dev container. It reads the configuration files and
// asks Docker nothing.
func (a *API) Status(root string) (Status, error) { return a.m.status(root) }

func (m *manager) status(root string) (Status, error) {
	st := Status{Configs: []devcontainer.Config{}, State: stateStopped, Elevated: []string{}}
	switch err := m.check(root); {
	case errors.Is(err, errRestricted):
	case err != nil:
		return st, err
	default:
		st.Trusted = true
	}
	st.Configs = devcontainer.Find(root)
	m.mu.Lock()
	var c *devcontainer.Container
	if p := m.projects[root]; p != nil {
		st.State, st.Config, st.Run, st.Error, c = p.state, p.config, p.run, p.err, p.container
	}
	rec, _ := m.recordLocked(root, st.Config)
	m.mu.Unlock()
	for _, conf := range st.Configs {
		if conf.Path == st.Config {
			st.Name = conf.Name
		}
	}
	if c == nil {
		return st, nil
	}
	st.Folder, st.Unmapped, st.Shell = c.Folder, c.Unmapped, c.ShellLine()
	st.Elevated = append(st.Elevated, c.Elevated...)
	if def, err := devcontainer.Load(root, st.Config); err != nil {
		st.Changed = true
	} else if sum, err := def.Fingerprint(); err == nil {
		st.Changed = rec.Made != "" && sum != rec.Made
	}
	return st, nil
}

// Refresh is Status after asking Docker whether the container still runs.
func (a *API) Refresh(root string) (Status, error) {
	_, _ = a.m.use(a.m.host.Context(), root) // a container that is gone is dropped
	return a.m.status(root)
}

// Start starts root's container from the configuration config and returns
// when it runs; rebuild replaces the one that runs. Flint asks first when the
// files are new or changed. started is false when the user said no or stopped
// it.
func (a *API) Start(root, config string, rebuild bool) (started bool, err error) {
	err = a.m.up(a.m.host.Context(), root, config, rebuild)
	if errors.Is(err, errCancelled) {
		return false, nil
	}
	return err == nil, err
}

// Stop stops root's container.
func (a *API) Stop(root string) error { return a.m.down(a.m.host.Context(), root) }

// OpenTerminal shows a shell in root's container in the terminal tab id,
// which the frontend picked.
func (a *API) OpenTerminal(id, root string, cols, rows int) error {
	mark := newMark()
	c, shell, err := a.m.shell(a.m.host.Context(), root, mark)
	if err != nil {
		return err
	}
	cmd := exec.Command(shell.Program, shell.Args...)
	cmd.Env = terminal.Environ()
	size := func(cols, rows int) *pty.Winsize {
		return &pty.Winsize{Cols: uint16(min(max(cols, 1), 1000)), Rows: uint16(min(max(rows, 1), 1000))}
	}
	f, err := pty.StartWithSize(cmd, size(cols, rows))
	if err != nil {
		return err
	}
	s := &shellSession{cmd: cmd, pty: f, container: c, mark: mark, ended: make(chan struct{})}
	go s.wait()
	err = a.m.host.StartStream(id, "Dev container", terminal.Stream{
		Reader: f, Writer: f,
		Resize:   func(cols, rows int) error { return pty.Setsize(f, size(cols, rows)) },
		Close:    s.close,
		ExitCode: s.exitCode,
	})
	if err != nil {
		s.close()
	}
	return err
}

// hangUpTimeout bounds ending a terminal's processes in the container.
const hangUpTimeout = 3 * time.Second

// shellSession is a `docker exec` with a terminal of this computer around it.
type shellSession struct {
	cmd       *exec.Cmd
	pty       *os.File
	container *devcontainer.Container
	mark      string
	ended     chan struct{}
	once      sync.Once
}

func (s *shellSession) wait() {
	_ = s.cmd.Wait()
	close(s.ended)
}

// close hangs up as closing a terminal does: the shell and what runs in it
// get SIGHUP there, since ending docker's program here would leave them.
func (s *shellSession) close() {
	s.once.Do(func() {
		select {
		case <-s.ended:
		default:
			ctx, cancel := context.WithTimeout(context.Background(), hangUpTimeout)
			defer cancel()
			_ = s.container.Signal(ctx, s.mark, "HUP")
			_ = proctree.Kill(s.cmd.Process)
		}
		_ = s.pty.Close()
	})
}

func (s *shellSession) exitCode() int {
	<-s.ended
	return s.cmd.ProcessState.ExitCode()
}

// newMark is a random value for devcontainer.ExecOptions.Mark.
func newMark() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
