// Package terminal runs interactive shells in pseudo-terminals, so agents like
// claude or codex can run inside Flint exactly as in a regular terminal emulator.
package terminal

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"flint/internal/shellenv"
	"runtime"
)

// maxEmit caps how many bytes are coalesced into one output event.
const maxEmit = 64 * 1024

// Events receives terminal output and exit notifications.
type Events interface {
	Output(id string, data []byte)
	Exited(id string, code int)
	// Title reports a change of what the terminal runs or where its shell is.
	Title(id string, info Info)
	// AgentState reports a change of the state an agent CLI in the terminal
	// reports (the Agent* constants), see agentstate.go.
	AgentState(id, state string)
}

// Options configure a new terminal session.
type Options struct {
	Cwd  string
	Cols int
	Rows int
	// Shell and Args default to the terminal shell (the manager's setting,
	// else the system's default: $SHELL -l, PowerShell on Windows).
	Shell string
	Args  []string
	// Env adds variables ("AWS_PROFILE=prod") on top of Environ.
	Env []string
}

type session struct {
	con console

	titleMu    sync.Mutex
	titleTimer *time.Timer
	info       Info // last reported
	fgGroup    int  // foreground process group of info.Command, 0 at the prompt
	done       bool
	gone       chan struct{} // closed once the shell has been waited for
	agent      agentTracker
}

// defaultKillGrace is how long a shell has to leave after SIGHUP before its
// process group is killed: 5 s on macOS and Linux. On Windows, closing the
// pseudo console gives console programs up to about 5 s to handle
// CTRL_CLOSE_EVENT before Windows ends them; shells leave at once, so waiting
// as long only makes a tab with a busy program take 5 s to close: 1 s.
func defaultKillGrace(goos string) time.Duration {
	if goos == "windows" {
		return time.Second
	}
	return 5 * time.Second
}

// Manager owns all running terminal sessions.
type Manager struct {
	events Events

	mu        sync.Mutex
	shell     shellenv.Shell // the terminal.shell setting; zero: the system's default
	sessions  map[string]*session
	streams   map[string]*streamSession
	killGrace time.Duration
}

// NewManager creates a manager that reports output through events.
func NewManager(events Events) *Manager {
	return &Manager{events: events, sessions: map[string]*session{}, streams: map[string]*streamSession{}, killGrace: defaultKillGrace(runtime.GOOS)}
}

// SetKillGrace changes how long a shell may outlive Close and CloseAll
// (defaultKillGrace); tests shorten it.
func (m *Manager) SetKillGrace(d time.Duration) {
	m.mu.Lock()
	m.killGrace = d
	m.mu.Unlock()
}

// SetShell sets the shell new terminals start (the terminal.shell setting);
// the zero value means the system's default.
func (m *Manager) SetShell(sh shellenv.Shell) {
	m.mu.Lock()
	m.shell = sh
	m.mu.Unlock()
}

// ErrUnsupported is returned by Start where the system has no pseudo-terminal
// (Windows before 10 1809).
var ErrUnsupported = errors.New("terminals need Windows 10 1809 or later")

// Start launches a shell in a new PTY under the given id.
func (m *Manager) Start(id string, opts Options) error {
	if !ptySupported() {
		return ErrUnsupported
	}
	m.mu.Lock()
	_, exists := m.sessions[id]
	setting := m.shell
	m.mu.Unlock()
	if exists {
		return fmt.Errorf("terminal %q already running", id)
	}

	shell, args := opts.Shell, opts.Args
	if shell == "" {
		sh, err := shellenv.TerminalShell(setting)
		if err != nil {
			return err
		}
		shell, args = sh.Path, sh.Args
	}
	con, err := startConsole(shell, args, opts.Cwd, append(Environ(), opts.Env...), opts.Cols, opts.Rows)
	if err != nil {
		return fmt.Errorf("start shell %s: %w", shell, err)
	}
	s := &session{con: con, gone: make(chan struct{})}

	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()

	go m.pump(id, s)
	return nil
}

// Write sends user input (keystrokes, pastes) to the shell.
func (m *Manager) Write(id string, data []byte) error {
	if st := m.stream(id); st != nil {
		if st.Writer == nil {
			return fmt.Errorf("terminal %q is read-only", id)
		}
		_, err := st.Writer.Write(data)
		return err
	}
	s, err := m.get(id)
	if err != nil {
		return err
	}
	_, err = s.con.Write(data)
	return err
}

// Resize updates the PTY window size; full-screen programs redraw on SIGWINCH.
func (m *Manager) Resize(id string, cols, rows int) error {
	if st := m.stream(id); st != nil {
		if st.Resize == nil {
			return nil
		}
		return st.Resize(cols, rows)
	}
	s, err := m.get(id)
	if err != nil {
		return err
	}
	return s.con.Resize(cols, rows)
}

// Cwd returns the shell's current directory (it follows `cd`), so a restarted
// Flint can reopen the terminal where the user left it.
func (m *Manager) Cwd(id string) (string, error) {
	s, err := m.get(id)
	if err != nil {
		return "", err
	}
	return processCwd(s.con.Pid())
}

// Close hangs up the shell and its children.
func (m *Manager) Close(id string) {
	m.mu.Lock()
	st := m.streams[id]
	delete(m.streams, id)
	m.mu.Unlock()
	if st != nil {
		if st.Close != nil {
			st.Close()
		}
		return
	}
	m.mu.Lock()
	s := m.sessions[id]
	delete(m.sessions, id)
	grace := m.killGrace
	m.mu.Unlock()
	if s != nil {
		s.con.HangUp(s.gone, grace)
	}
}

// CloseAll terminates every session, e.g. on app shutdown.
func (m *Manager) CloseAll() {
	m.mu.Lock()
	all := m.sessions
	m.sessions = map[string]*session{}
	streams := m.streams
	m.streams = map[string]*streamSession{}
	grace := m.killGrace
	m.mu.Unlock()
	for _, s := range all {
		s.con.HangUp(s.gone, grace)
	}
	for _, st := range streams {
		if st.Close != nil {
			st.Close()
		}
	}
}

func (m *Manager) get(id string) (*session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return nil, fmt.Errorf("terminal %q not running", id)
	}
	return s, nil
}

// pump forwards PTY output until the shell exits. Reads are coalesced while more data
// is immediately available, so floods (e.g. `cat` of a big file) don't produce
// thousands of tiny events, while interactive echo stays instant.
func (m *Manager) pump(id string, s *session) {
	chunks := make(chan []byte, 256)
	go func() {
		defer close(chunks)
		buf := make([]byte, 32*1024)
		for {
			n, err := s.con.Read(buf)
			if n > 0 {
				chunks <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				return
			}
		}
	}()

	Coalesce(chunks, func(data []byte) {
		m.events.Output(id, data)
		m.scanAgent(id, s, data) // after the bytes went on: reading them never delays the screen
		m.noteActivity(id, s)
	})
	s.stopTitle()

	code, err := s.con.Wait()
	if err != nil {
		code = -1
	}
	_ = s.con.Close()
	close(s.gone)

	m.mu.Lock()
	if m.sessions[id] == s {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	m.events.Exited(id, code)
}

// Coalesce forwards chunks to emit until the channel closes, merging chunks that
// are already waiting (up to maxEmit bytes) into one call: floods become a few
// large events while interactive echo stays instant.
func Coalesce(chunks <-chan []byte, emit func([]byte)) {
	for chunk := range chunks {
		pending := chunk
	drain:
		for len(pending) < maxEmit {
			select {
			case more, ok := <-chunks:
				if !ok {
					break drain
				}
				pending = append(pending, more...)
			default:
				break drain
			}
		}
		emit(pending)
	}
}

// Environ is the process environment plus what terminal programs expect (TERM,
// colors, a UTF-8 locale).
func Environ() []string {
	env := os.Environ()
	return append(env,
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"TERM_PROGRAM=flint",
		"LANG="+langOrDefault(),
	)
}

func langOrDefault() string {
	if lang := os.Getenv("LANG"); lang != "" {
		return lang
	}
	return "en_US.UTF-8"
}
