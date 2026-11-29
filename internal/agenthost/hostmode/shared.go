package hostmode

import (
	"context"
	"net"
)

// The run directory serves a second socket: the command line's
// (internal/cli/clisock), which the window listens on. These are the host's
// own rules for the directory, the lock, the token and the socket, exported
// so both sockets keep to the same ones.

// PeerCredSupported is whether this platform can tell the uid of a socket's
// peer.
const PeerCredSupported = peerCredSupported

// PrepareRunDir creates dir as private to the user (0700; on Windows a
// protected access list for the user and SYSTEM) and refuses one that is a
// link or another user's.
func PrepareRunDir(dir string) error { return prepareDir(dir) }

// AcquireLock takes the exclusive lock of path without waiting
// (ErrAlreadyRunning when another process holds it); release drops it.
func AcquireLock(path string) (release func(), err error) {
	l, err := acquireLock(path)
	if err != nil {
		return nil, err
	}
	return l.release, nil
}

// WriteToken replaces path with a fresh 256-bit random token (private to the
// user, O_EXCL) and returns it. The caller holds the lock.
func WriteToken(path string) (string, error) { return writeToken(path) }

// ReadToken reads a token file after checking it is a private regular file
// of ours; a missing file is ErrNotRunning.
func ReadToken(path string) (string, error) { return readToken(path) }

// Listen listens at addr (a SockAddr): a Unix socket of mode 0600 that
// replaces a stale one (the caller holds the lock), or a named pipe only the
// current user can open.
func Listen(addr string) (net.Listener, error) { return listenAddr(addr) }

// DialAddr connects to the server listening at addr; one nobody listens on is
// ErrNotRunning (wrapped).
func DialAddr(ctx context.Context, addr string) (net.Conn, error) { return dialAddr(ctx, addr) }

// CheckPeer refuses a connection whose other end is not the current user
// (the kernel's credentials of a Unix socket's peer; a pipe's were checked
// when it was accepted).
func CheckPeer(c net.Conn) error { return checkPeer(c) }

// PeerPID is the pid of the process at the other end of c, as the kernel
// recorded it when it connected.
func PeerPID(c net.Conn) (int, error) { return peerPID(c) }

// RemoveSocket deletes the socket file at addr when its server is done; a
// named pipe goes with its last handle, so there is nothing to do for one.
func RemoveSocket(addr string) { removeSocket(addr) }

// NoPeerCredMessage says why a socket is not served where peers cannot be
// identified; consequence is what follows from it ("no command line").
func NoPeerCredMessage(goos, consequence string) string {
	if goos == "windows" {
		return "not supported on Windows yet: " + consequence
	}
	return "this system cannot identify a socket's peer: " + consequence
}
