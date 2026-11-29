//go:build unix

package hostmode

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"syscall"
)

// currentSID is the user's Windows SID; there is none here.
func currentSID() string { return "" }

// listenAddr listens on the Unix socket at path (see listen).
func listenAddr(path string) (net.Listener, error) {
	ln, err := listen(path)
	if err != nil {
		return nil, err
	}
	return ln, nil
}

// dialAddr connects to the Unix socket at path; one nobody listens on is
// ErrNotRunning.
func dialAddr(ctx context.Context, path string) (net.Conn, error) {
	d := net.Dialer{Timeout: dialTimeout}
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			// A socket nobody listens on: a host that died, or one still starting.
			return nil, fmt.Errorf("%w (%v)", ErrNotRunning, err)
		}
		return nil, fmt.Errorf("connect: %w", err)
	}
	return conn, nil
}

// checkPeer refuses a connection from another user, by the credentials the
// kernel recorded at connect time.
func checkPeer(c net.Conn) error {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return errors.New("not a Unix socket")
	}
	uid, err := peerUID(uc)
	if err != nil {
		return err
	}
	if uid != uint32(os.Getuid()) {
		return fmt.Errorf("the peer is user %d", uid)
	}
	return nil
}

// peerPID is the pid of the process at the other end of c.
func peerPID(c net.Conn) (int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, errors.New("not a Unix socket")
	}
	return peerPIDOf(uc)
}

// removeSocket deletes the socket file at path when the server is done.
func removeSocket(path string) { _ = os.Remove(path) }
