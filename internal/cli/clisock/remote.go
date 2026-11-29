package clisock

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"time"

	"flint/internal/cli"
	"flint/internal/jsonrpc"
	"flint/internal/remoteproto"
	"flint/internal/terminal"
)

// Remote workspaces on the socket (docs/design/remote-workspaces.md): the
// first line of a connection is either a cli.run request, as ever, or the
// bridge's remote.open notification, which makes the connection a remote
// session. The socket keeps the peer, the token and the classification; the
// session itself (hello, the command allowlist, ui.confirm, remote.changed)
// is the owner's (Options.Remote).

// Texts of a refusal (remote.refused).
const (
	// RefusedDesktop: this Flint is the desktop app.
	RefusedDesktop = "this Flint is the desktop app: remote workspaces drive the headless daemon (flint daemon --allow-desktop <folder>)"
	// RefusedNoFlag: a daemon started without --allow-desktop.
	RefusedNoFlag = "this daemon does not accept the desktop app: restart it with --allow-desktop"
	// RefusedBusy: too many remote sessions.
	RefusedBusy = "this daemon serves as many desktop sessions as it allows already"
	// RemoteWhat names a remote session's caller.
	RemoteWhat = "Flint's desktop app on another computer, over ssh"
)

// RemoteOpen is what Options.Remote gets for an accepted remote session.
type RemoteOpen struct {
	// RPC is the connection: the session answers its requests through
	// RemoteSession.Request, and asks the desktop with RPC.Call.
	RPC *jsonrpc.Conn
	// Who classifies the bridge again (before each command that acts).
	Who func() cli.Caller
	// PID is the bridge's process.
	PID int
	// Hangup closes the connection (the session's hello never came).
	Hangup func()
}

// RemoteSession serves one remote session.
type RemoteSession interface {
	// Request answers a request of the desktop (ctx ends with the
	// connection).
	Request(ctx context.Context, method string, params json.RawMessage) (any, error)
	// Notify handles a notification of the desktop, in order, without blocking.
	Notify(method string, params json.RawMessage)
	// Close is called once when the connection ends.
	Close()
}

// openRemote handles the bridge's first line. It returns the session, or nil
// after it refused the connection (the line of refusal is written, the
// caller closes).
func (s *Server) openRemote(c net.Conn, pid int, perr error, rpc *jsonrpc.Conn, params json.RawMessage) RemoteSession {
	refuse := func(reason string) RemoteSession {
		line, _ := jsonrpc.Marshal(map[string]any{"jsonrpc": "2.0", "method": remoteproto.NotifyRefused, "params": remoteproto.Refused{Reason: reason}})
		_ = c.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_, _ = c.Write(append(line, '\n'))
		return nil
	}
	var open remoteproto.Open
	if err := json.Unmarshal(params, &open); err != nil || subtle.ConstantTimeCompare([]byte(open.Token), []byte(s.token)) != 1 {
		return nil // no reply: not our own bridge
	}
	if s.o.Remote == nil {
		reason := s.o.RemoteOff
		if reason == "" {
			reason = RefusedDesktop
		}
		s.logRemote("refused", "reason", reason)
		return refuse(reason)
	}
	if int(s.remotes.Add(1)) > remoteproto.MaxSessions {
		s.remotes.Add(-1)
		s.logRemote("refused", "reason", RefusedBusy)
		return refuse(RefusedBusy)
	}
	if perr != nil {
		s.remotes.Add(-1)
		return refuse("Flint could not tell which process connected: " + perr.Error())
	}
	// The pid is pinned to the process that connected, so that a walk of it
	// (now and before each command that acts) is never one of a later
	// process that got the same pid; a walk counts only when the pinned
	// process outlived it. Where the process cannot be pinned the session
	// is refused.
	pinPeer := s.o.PinPeer
	if pinPeer == nil {
		pinPeer = PinPeer
	}
	uc, ok := c.(*net.UnixConn) // a remote session comes only over the Unix socket
	if !ok {
		return refuse("remote workspaces are not available on this system")
	}
	pin, err := pinPeer(uc, pid)
	if err != nil {
		s.remotes.Add(-1)
		s.logRemote("refused", "reason", err.Error(), "pid", pid)
		return refuse(err.Error())
	}
	walk := func() (cli.Caller, error) {
		if err := pin.Alive(); err != nil {
			return cli.Caller{}, err
		}
		caller, err := s.o.RemoteWho(pid)
		if err != nil {
			return cli.Caller{}, err
		}
		if err := pin.Alive(); err != nil {
			return cli.Caller{}, err
		}
		return caller, nil
	}
	if _, err := walk(); err != nil {
		s.remotes.Add(-1)
		pin.Close()
		s.logRemote("refused", "reason", err.Error(), "pid", pid)
		return refuse(err.Error())
	}
	who := func() cli.Caller {
		caller, err := walk()
		if err != nil {
			return cli.Caller{Unknown: true, What: err.Error()}
		}
		return caller
	}
	_ = c.SetReadDeadline(time.Time{})
	s.logRemote("opened", "pid", pid)
	rs := s.o.Remote(RemoteOpen{RPC: rpc, Who: who, PID: pid, Hangup: func() { _ = c.Close() }})
	if rs == nil {
		s.remotes.Add(-1)
		pin.Close()
		return nil
	}
	return pinnedSession{RemoteSession: rs, pin: pin}
}

// pinnedSession lets go of the pinned bridge when the session ends.
type pinnedSession struct {
	RemoteSession
	pin Pinned
}

func (p pinnedSession) Close() {
	p.RemoteSession.Close()
	p.pin.Close()
}

// ViaSSH decides whether the process pid, which sent remote.open, was started
// by an ssh server: a bridge (flint --remote-stdio) that sshd runs for the
// user's own desktop app. It is accepted when
//
//   - Classify does not call it an agent's or unknown (an agent on this
//     machine that runs the bridge itself, under the daemon or under an agent
//     CLI, is refused; a bridge without a terminal, which sshd's -T makes, is
//     expected to be Detached), and
//   - its walk up reaches a process named sshd or sshd-session of another
//     user (the ssh server's: root's, or another user's), and every process between is of this
//     user (or an unprivileged sshd child of the server, named so) and none
//     is an agent CLI or Flint.
//
// A daemon that runs as root refuses every bridge: the server's uid is the
// user's own then, and a root process can rename itself sshd. The error is the
// sentence for remote.refused. The limit is stated in the design: a process of
// this user that can ssh into this machine passes too.
func ViaSSH(pid int, t Tree, f Facts) (cli.Caller, error) {
	c := Classify(pid, t, f)
	switch {
	case c.Agent:
		return cli.Caller{}, fmt.Errorf("the bridge runs under an agent (%s) on this machine: only Flint's own desktop app, over ssh, may drive this daemon", c.What)
	case c.Unknown:
		return cli.Caller{}, fmt.Errorf("Flint could not tell where the bridge comes from (%s)", c.What)
	}
	cur := pid
	for range maxDepth {
		p, err := t.Parent(cur)
		if err != nil {
			return cli.Caller{}, fmt.Errorf("the bridge's ancestry cannot be read (%v): it must come from an ssh server", err)
		}
		if cur != pid {
			if cur == f.Self {
				return cli.Caller{}, errors.New("the bridge runs under Flint itself: it must come from an ssh server")
			}
			args, aerr := t.Args(cur)
			switch {
			case aerr == nil && sshServer(args) && p.UID == f.UID && p.UID == 0:
				// A process of root named sshd cannot be told from the real
				// server (any root process can rename itself), so a daemon that
				// runs as root is not driven remotely.
				return cli.Caller{}, errors.New("the daemon runs as root: a root login cannot be told from a root process named sshd, so remote workspaces are refused; run the daemon as an unprivileged user")
			case aerr == nil && sshServer(args) && p.UID != f.UID:
				// The ssh server: another user's (the server's, root's).
				return cli.Caller{Remote: true, PID: pid, Program: "flint", What: RemoteWhat}, nil
			case p.UID != f.UID:
				return cli.Caller{}, fmt.Errorf("the bridge runs under a process of another user (%d) that is not an ssh server", p.UID)
			case aerr != nil:
				return cli.Caller{}, fmt.Errorf("the command line of process %d cannot be read: the bridge must come from an ssh server", cur)
			case !sshServer(args) && (f.Agents[terminal.ProgramName(args)] || terminal.ProgramName(args) == "flint"):
				return cli.Caller{}, fmt.Errorf("the bridge runs under %s: it must come from an ssh server", terminal.ProgramName(args))
			}
		}
		if p.PPID <= 1 {
			return cli.Caller{}, errors.New("the bridge was not started by an ssh server (a shell or a scheduled job on this machine)")
		}
		cur = p.PPID
	}
	return cli.Caller{}, fmt.Errorf("more than %d processes above the bridge", maxDepth)
}

// sshServer: the command line is an sshd process ("sshd", "sshd-session",
// "sshd: user@notty" as sshd retitles itself).
func sshServer(args []string) bool {
	if len(args) == 0 {
		return false
	}
	first := strings.Fields(args[0])
	if len(first) == 0 {
		return false
	}
	name := strings.TrimSuffix(filepath.Base(first[0]), ":")
	return name == "sshd" || name == "sshd-session"
}

// logRemote logs a remote session's opening or refusal (never a token).
func (s *Server) logRemote(what string, args ...any) {
	slog.Info("remote session "+what, args...)
}
