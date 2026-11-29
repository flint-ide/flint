package clisock

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"

	"flint/internal/agenthost/hostmode"
	"flint/internal/cli"
	"flint/internal/config"
	"flint/internal/jsonrpc"
	"flint/internal/remoteproto"
)

// The bridge is what ssh starts on the remote machine for the desktop app:
// `flint --remote-stdio` (docs/design/remote-workspaces.md, "The bridge"). It
// opens no listener and no port. It reads the daemon's token from its 0600
// file (the token never crosses ssh), connects to the daemon's socket,
// writes the one remote.open line, and copies bytes both ways unchanged. It
// parses nothing: every check is the daemon's, which sees the bridge as the
// socket's peer.

// NoDaemonText is what the bridge says when no daemon runs.
const NoDaemonText = "flint: no Flint daemon runs on this machine for %s: start one with flint daemon --allow-desktop --trust <folder>"

// bridgeMain runs the bridge when the arguments are exactly --remote-stdio,
// and exits; otherwise it returns.
func bridgeMain(args []string) {
	if len(args) != 1 || args[0] != remoteproto.Flag {
		return
	}
	dir, err := config.Dir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "flint: %v\n", err)
		os.Exit(cli.ExitFailed)
	}
	os.Exit(Bridge(context.Background(), PathsFor(dir), os.Stdin, os.Stdout, os.Stderr))
}

// Bridge connects to the daemon at p and relays stdin and stdout until
// either side ends. It returns the exit status.
func Bridge(ctx context.Context, p Paths, stdin io.Reader, stdout, stderr io.Writer) int {
	token, err := hostmode.ReadToken(p.Token)
	if err != nil {
		return noDaemon(stderr, p, err)
	}
	d := net.Dialer{Timeout: dialTimeout}
	nc, err := d.DialContext(ctx, "unix", p.Sock)
	if err != nil {
		return noDaemon(stderr, p, err)
	}
	conn := nc.(*net.UnixConn)
	defer conn.Close()
	line, err := jsonrpc.Marshal(map[string]any{"jsonrpc": "2.0", "method": remoteproto.MethodOpen, "params": remoteproto.Open{Token: token}})
	if err != nil {
		fmt.Fprintf(stderr, "flint: %v\n", err)
		return cli.ExitFailed
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		fmt.Fprintf(stderr, "flint: %v\n", err)
		return cli.ExitFailed
	}
	go func() { // the desktop to the daemon; its end closes our write side
		_, _ = io.Copy(conn, stdin)
		_ = conn.CloseWrite()
	}()
	// The daemon to the desktop, until the daemon closes. stdin may block
	// for good (a terminal): the daemon's end is the end, and the process
	// exits with it.
	_, _ = io.Copy(stdout, conn)
	return 0
}

func noDaemon(stderr io.Writer, p Paths, err error) int {
	if errors.Is(err, hostmode.ErrNotRunning) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) {
		fmt.Fprintf(stderr, NoDaemonText+"\n", p.Dir)
		return remoteproto.ExitNoDaemon
	}
	fmt.Fprintf(stderr, "flint: %v\n", err)
	return cli.ExitFailed
}
