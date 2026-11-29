//go:build windows

package hostmode

import (
	"context"
	"errors"
	"net"

	"flint/internal/winpipe"
)

// currentSID is the user's SID, which keeps users apart in the machine-wide
// pipe namespace; "" only if it cannot be read (the pipe name then still
// holds the run directory).
func currentSID() string {
	sid, err := winpipe.CurrentUser()
	if err != nil {
		return ""
	}
	return sid.String()
}

// listenAddr creates the named pipe addr, only the user can open it.
func listenAddr(addr string) (net.Listener, error) {
	ln, err := winpipe.Listen(addr)
	if err != nil {
		return nil, err
	}
	return ln, nil
}

// dialAddr opens the named pipe addr after checking that its server is ours.
func dialAddr(ctx context.Context, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	c, err := winpipe.Dial(ctx, addr)
	if err != nil {
		if errors.Is(err, winpipe.ErrNotRunning) {
			return nil, errors.Join(ErrNotRunning, err)
		}
		return nil, err
	}
	return c, nil
}

// checkPeer: winpipe.Listener.Accept already refused every client that is not
// the current user at our integrity level or above, before a byte was read.
func checkPeer(net.Conn) error { return nil }

// peerPID is the client's process id as the kernel recorded it.
func peerPID(c net.Conn) (int, error) {
	pc, ok := c.(*winpipe.Conn)
	if !ok {
		return 0, errors.New("not a named pipe")
	}
	return pc.PeerPID(), nil
}

// removeSocket: a pipe disappears with its last handle.
func removeSocket(string) {}
