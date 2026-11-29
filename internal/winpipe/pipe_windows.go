//go:build windows

package winpipe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const bufSize = 64 * 1024

type addr string

func (addr) Network() string  { return "pipe" }
func (a addr) String() string { return string(a) }

// CurrentUser is the SID this process runs as.
func CurrentUser() (*windows.SID, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return u.User.Sid.Copy()
}

// tokenIdentity is a token's user (as a string SID) and integrity level (the
// last sub-authority of its label, 0x2000 medium, 0x3000 high).
func tokenIdentity(t windows.Token) (string, uint32, error) {
	u, err := t.GetTokenUser()
	if err != nil {
		return "", 0, err
	}
	var n uint32
	_ = windows.GetTokenInformation(t, windows.TokenIntegrityLevel, nil, 0, &n)
	if n == 0 || n > 4096 {
		return "", 0, errors.New("cannot read the integrity level")
	}
	buf := make([]byte, n)
	if err := windows.GetTokenInformation(t, windows.TokenIntegrityLevel, &buf[0], n, &n); err != nil {
		return "", 0, err
	}
	sid := (*windows.Tokenmandatorylabel)(unsafe.Pointer(&buf[0])).Label.Sid
	count := sid.SubAuthorityCount()
	if count == 0 {
		return "", 0, errors.New("empty integrity label")
	}
	return u.User.Sid.String(), sid.SubAuthority(uint32(count - 1)), nil
}

func selfIdentity() (string, uint32, error) {
	return tokenIdentity(windows.GetCurrentProcessToken())
}

// processIdentity reads a process's user and integrity level; a process that
// cannot be opened (gone, protected, another user's) is an error.
func processIdentity(pid uint32) (string, uint32, error) {
	if pid == 0 {
		return "", 0, errors.New("the other end's process is unknown")
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", 0, err
	}
	defer windows.CloseHandle(h)
	var tok windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok); err != nil {
		return "", 0, err
	}
	defer tok.Close()
	return tokenIdentity(tok)
}

// Listener accepts connections on a pipe only the current user can open.
type Listener struct {
	name    string
	name16  *uint16
	sa      windows.SecurityAttributes
	sd      *windows.SECURITY_DESCRIPTOR // referenced by sa
	ownSID  string
	ownLvl  uint32
	connEv  windows.Handle // signalled when a client connects
	closeEv windows.Handle // signalled by Close

	acceptMu  sync.Mutex
	pending   windows.Handle // the instance waiting for a client (never 0 once listening)
	closed    atomic.Bool
	closeOnce sync.Once
}

// Listen creates the pipe name (\\.\pipe\…) as its first instance, so a name
// someone else already holds is an error, not shared. Only the current user
// and SYSTEM may open it, remote clients are rejected, and a client of a
// lower integrity level than this process cannot write to it.
func Listen(name string) (*Listener, error) {
	if err := ValidName(name); err != nil {
		return nil, err
	}
	sid, lvl, err := selfIdentity()
	if err != nil {
		return nil, fmt.Errorf("winpipe: who am I: %w", err)
	}
	sd, err := windows.SecurityDescriptorFromString(sddl(sid, lvl))
	if err != nil {
		return nil, fmt.Errorf("winpipe: security descriptor: %w", err)
	}
	name16, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	l := &Listener{name: name, name16: name16, sd: sd, ownSID: sid, ownLvl: lvl}
	l.sa = windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(l.sa)), SecurityDescriptor: sd}
	if l.connEv, err = windows.CreateEvent(nil, 1, 0, nil); err != nil {
		return nil, err
	}
	if l.closeEv, err = windows.CreateEvent(nil, 1, 0, nil); err != nil {
		windows.CloseHandle(l.connEv)
		return nil, err
	}
	h, err := l.newInstance(true)
	if err != nil {
		windows.CloseHandle(l.connEv)
		windows.CloseHandle(l.closeEv)
		return nil, fmt.Errorf("listen on %s (is another Flint using it?): %w", name, err)
	}
	l.pending = h
	return l, nil
}

func (l *Listener) newInstance(first bool) (windows.Handle, error) {
	flags := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	if first {
		flags |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}
	return windows.CreateNamedPipe(l.name16, flags,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		windows.PIPE_UNLIMITED_INSTANCES, bufSize, bufSize, 0, &l.sa)
}

// Addr is the pipe's name.
func (l *Listener) Addr() net.Addr { return addr(l.name) }

var errClosing = errors.New("listener closing")

// connect waits for a client on the instance h or for Close.
func (l *Listener) connect(h windows.Handle) error {
	_ = windows.ResetEvent(l.connEv)
	ov := windows.Overlapped{HEvent: l.connEv}
	err := windows.ConnectNamedPipe(h, &ov)
	switch err {
	case nil, windows.ERROR_PIPE_CONNECTED:
		return nil // a client came first
	case windows.ERROR_IO_PENDING:
	default:
		return err
	}
	ev, werr := windows.WaitForMultipleObjects([]windows.Handle{l.connEv, l.closeEv}, false, windows.INFINITE)
	switch ev {
	case windows.WAIT_OBJECT_0:
		var n uint32
		return windows.GetOverlappedResult(h, &ov, &n, false)
	case windows.WAIT_OBJECT_0 + 1:
		_ = windows.CancelIoEx(h, &ov)
		var n uint32
		_ = windows.GetOverlappedResult(h, &ov, &n, true) // the kernel is done with ov
		return errClosing
	}
	return fmt.Errorf("winpipe: wait: %w", werr)
}

// Accept returns the next connection from the current user at our integrity
// level or above; others are refused (closed) and never seen by the caller.
// It always keeps one instance waiting, and creates the next before it hands
// over the connected one, so the name never has zero instances: that is the
// moment someone else could create it.
func (l *Listener) Accept() (net.Conn, error) {
	l.acceptMu.Lock()
	defer l.acceptMu.Unlock()
	for {
		if l.closed.Load() {
			return nil, net.ErrClosed
		}
		if l.pending == 0 {
			h, err := l.newInstance(false)
			if err != nil {
				return nil, fmt.Errorf("winpipe: new instance: %w", err)
			}
			l.pending = h
		}
		h := l.pending
		switch err := l.connect(h); err {
		case nil:
		case errClosing:
			return nil, net.ErrClosed
		case windows.ERROR_NO_DATA: // the client already left
			_ = windows.DisconnectNamedPipe(h)
			continue
		default:
			_ = windows.CloseHandle(h)
			l.pending = 0
			return nil, fmt.Errorf("winpipe: accept: %w", err)
		}
		next, nerr := l.newInstance(false)
		l.pending = next // 0 when it failed
		if nerr != nil {
			_ = windows.CloseHandle(h)
			return nil, fmt.Errorf("winpipe: new instance: %w", nerr)
		}
		var pid uint32
		if err := windows.GetNamedPipeClientProcessId(h, &pid); err == nil {
			if sid, lvl, err := processIdentity(pid); err == nil && checkPeer(sid, lvl, l.ownSID, l.ownLvl) == nil {
				if f := os.NewFile(uintptr(h), l.name); f != nil {
					return &Conn{File: f, name: l.name, pid: int(pid)}, nil
				}
			}
		}
		_ = windows.CloseHandle(h) // refused: unknown, another user, or a lower level
	}
}

// Close stops listening: a pending Accept returns net.ErrClosed, and the
// waiting instance goes (connections already accepted live on).
func (l *Listener) Close() error {
	l.closeOnce.Do(func() {
		l.closed.Store(true)
		_ = windows.SetEvent(l.closeEv)
		l.acceptMu.Lock() // an Accept in progress has returned
		defer l.acceptMu.Unlock()
		if l.pending != 0 {
			_ = windows.CloseHandle(l.pending)
			l.pending = 0
		}
		_ = windows.CloseHandle(l.connEv)
		_ = windows.CloseHandle(l.closeEv)
	})
	return nil
}

// Conn is a net.Conn over a pipe handle, with deadlines. PeerPID is the
// client's process id (server side) or the server's (client side), as the
// kernel recorded it.
type Conn struct {
	*os.File
	name string
	pid  int
}

// PeerPID is the other end's process id.
func (c *Conn) PeerPID() int { return c.pid }

// LocalAddr and RemoteAddr are the pipe's name.
func (c *Conn) LocalAddr() net.Addr  { return addr(c.name) }
func (c *Conn) RemoteAddr() net.Addr { return addr(c.name) }

// Read reads from the pipe; a closed pipe is io.EOF.
func (c *Conn) Read(p []byte) (int, error) {
	n, err := c.File.Read(p)
	if err != nil && (errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED)) {
		return n, io.EOF
	}
	return n, err
}

var (
	kernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procWaitNamedPipe = kernel32.NewProc("WaitNamedPipeW")
)

// waitNamedPipe waits up to ms for a free instance of the pipe.
func waitNamedPipe(name *uint16, ms uint32) error {
	r, _, err := procWaitNamedPipe.Call(uintptr(unsafe.Pointer(name)), uintptr(ms))
	if r == 0 {
		return err
	}
	return nil
}

// Dial opens name as a client that allows the server to identify it but not
// to impersonate it, and returns only after checking that the server process
// runs as the current user at our level or above: a pipe squatted by someone
// else is refused before a byte (a token in hello) is written.
func Dial(ctx context.Context, name string) (*Conn, error) {
	if err := ValidName(name); err != nil {
		return nil, err
	}
	name16, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	ownSID, ownLvl, err := selfIdentity()
	if err != nil {
		return nil, fmt.Errorf("winpipe: who am I: %w", err)
	}
	var h windows.Handle
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err = windows.CreateFile(name16, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if err == nil {
			break
		}
		switch err {
		case windows.ERROR_FILE_NOT_FOUND:
			return nil, fmt.Errorf("%w: %s", ErrNotRunning, name)
		case windows.ERROR_PIPE_BUSY: // all instances are connected: wait for one
			slice := 100 * time.Millisecond
			if dl, ok := ctx.Deadline(); ok {
				slice = min(slice, max(time.Until(dl), time.Millisecond))
			}
			_ = waitNamedPipe(name16, uint32(slice/time.Millisecond))
		default:
			return nil, fmt.Errorf("winpipe: open %s: %w", name, err)
		}
	}
	var pid uint32
	if err := windows.GetNamedPipeServerProcessId(h, &pid); err != nil {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("winpipe: who listens on %s: %w", name, err)
	}
	sid, lvl, err := processIdentity(pid)
	if err == nil {
		err = checkPeer(sid, lvl, ownSID, ownLvl)
	}
	if err != nil {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("winpipe: refusing %s: %w", name, err)
	}
	f := os.NewFile(uintptr(h), name)
	if f == nil {
		windows.CloseHandle(h)
		return nil, errors.New("winpipe: bad handle")
	}
	return &Conn{File: f, name: name, pid: int(pid)}, nil
}
