package platform

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Launch is what a second launch hands to the running instance: its
// command line (os.Args, the program name first) and working directory.
// It is the shape of Wails v3's application.SecondInstanceData (Args,
// WorkingDir; Flint used no AdditionalData).
type Launch struct {
	Args       []string `json:"args"`
	WorkingDir string   `json:"workingDir"`
}

// InstanceOptions configures ClaimInstance.
type InstanceOptions struct {
	// ID names the instance: one running program per ID and user. Letters,
	// digits, '.', '_' and '-', at most 64 bytes (it becomes file names).
	ID string
	// OnLaunch is called, one launch at a time on a goroutine of its own,
	// with each later launch's data. It must not block for long: the second
	// launch waits until it has been called (up to HandoffTimeout).
	OnLaunch func(Launch)

	// Dir is where the lock and the socket live; "" means the per-user
	// default (see instanceDir). Tests set it.
	Dir string
	// Args and WorkingDir are what this process hands over when another
	// instance is running; nil and "" mean os.Args and os.Getwd().
	Args       []string
	WorkingDir string
	// HandoffTimeout bounds how long a second launch tries to reach the
	// first one (which may be starting and not listening yet); 0 means 5s.
	HandoffTimeout time.Duration
}

// ErrAlreadyRunning is returned by ClaimInstance in a second launch once
// its Launch has been handed to the running instance: the caller exits
// (Wails exited with SingleInstanceOptions.ExitCode, 0 for Flint).
var ErrAlreadyRunning = errors.New("another instance is running and has been handed this launch")

// Instance is the claim of the first instance; Close gives it up.
type Instance struct {
	lock     instanceLock
	ln       net.Listener
	sockPath string
	onLaunch func(Launch)

	closeOnce sync.Once
	done      chan struct{}
}

// maxLaunchBytes bounds one handed-over launch (a command line is far
// smaller; this only stops a runaway writer).
const maxLaunchBytes = 1 << 20

// ClaimInstance makes this process the single instance for opts.ID, or
// hands this launch to the instance that already is one.
//
//   - First instance: it takes a per-user lock (flock on Unix, a named
//     mutex on Windows, as Wails v3 does), listens on a per-user Unix-domain
//     socket and returns an *Instance; each later launch calls OnLaunch.
//   - Second launch: it connects to that socket, sends its Launch as one
//     JSON line, waits for the first instance's acknowledgement and returns
//     ErrAlreadyRunning. If the first instance doesn't answer within
//     HandoffTimeout, the error says so (and is not ErrAlreadyRunning).
//
// Wails v3.1.0 (pkg/application/single_instance*.go) used the lock file
// plus NSDistributedNotificationCenter on macOS, a D-Bus name and method on
// Linux, and a named mutex plus WM_COPYDATA to a message-only window on
// Windows. A Unix-domain socket does the hand-over on all three here
// (Windows 10 1803 and later have AF_UNIX, which Go's net package uses):
// it needs no session bus, no Cocoa run loop and no window of our own, and
// it is acknowledged, so a second launch never exits before the first one
// has its data.
func ClaimInstance(opts InstanceOptions) (*Instance, error) {
	if err := validInstanceID(opts.ID); err != nil {
		return nil, err
	}
	dir := opts.Dir
	if dir == "" {
		d, err := instanceDir()
		if err != nil {
			return nil, err
		}
		dir = d
	}
	sockPath := filepath.Join(dir, opts.ID+".sock")
	if err := checkSocketPath(sockPath); err != nil {
		return nil, err
	}
	lock, held, err := acquireInstanceLock(dir, opts.ID)
	if err != nil {
		return nil, err
	}
	if !held {
		return nil, handOff(sockPath, opts)
	}
	// We hold the lock, so a socket file left here belongs to an instance
	// that is gone.
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		lock.release()
		return nil, fmt.Errorf("single instance: listen: %w", err)
	}
	in := &Instance{lock: lock, ln: ln, sockPath: sockPath, onLaunch: opts.OnLaunch, done: make(chan struct{})}
	go in.serve()
	return in, nil
}

// Close stops listening and releases the lock; a later launch then becomes
// the first instance. Safe to call more than once.
func (in *Instance) Close() error {
	var err error
	in.closeOnce.Do(func() {
		err = in.ln.Close()
		<-in.done
		_ = os.Remove(in.sockPath)
		in.lock.release()
	})
	return err
}

func (in *Instance) serve() {
	defer close(in.done)
	for {
		c, err := in.ln.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return // closed
		}
		in.handle(c)
	}
}

// handle reads one launch, acknowledges it and calls OnLaunch. One at a
// time, as Wails' secondInstanceBuffer channel delivered them.
func (in *Instance) handle(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	line, err := bufio.NewReader(io.LimitReader(c, maxLaunchBytes)).ReadBytes('\n')
	if err != nil {
		return
	}
	var l Launch
	if json.Unmarshal(line, &l) != nil {
		return
	}
	if _, err := io.WriteString(c, "ok\n"); err != nil {
		return
	}
	if in.onLaunch != nil {
		in.onLaunch(l)
	}
}

// handOff sends this launch to the first instance.
func handOff(sockPath string, opts InstanceOptions) error {
	l := Launch{Args: opts.Args, WorkingDir: opts.WorkingDir}
	if l.Args == nil {
		l.Args = os.Args
	}
	if l.WorkingDir == "" {
		l.WorkingDir, _ = os.Getwd()
	}
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	timeout := opts.HandoffTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	deadline := time.Now().Add(timeout)
	// The first instance may hold the lock but not listen yet (it is
	// starting): retry until the deadline.
	for {
		err = sendLaunch(sockPath, data, deadline)
		if err == nil {
			return ErrAlreadyRunning
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("single instance: another instance holds the lock but did not answer: %w", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func sendLaunch(sockPath string, data []byte, deadline time.Time) error {
	c, err := net.DialTimeout("unix", sockPath, time.Until(deadline))
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(deadline)
	if _, err := c.Write(data); err != nil {
		return err
	}
	ack, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		return err
	}
	if ack != "ok\n" {
		return fmt.Errorf("unexpected answer %q", ack)
	}
	return nil
}

func validInstanceID(id string) error {
	if id == "" || len(id) > 64 {
		return fmt.Errorf("single instance: ID must be 1 to 64 bytes, got %d", len(id))
	}
	for _, r := range id {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			continue
		}
		return fmt.Errorf("single instance: ID %q contains %q", id, r)
	}
	if id == "." || id == ".." {
		return fmt.Errorf("single instance: ID %q is not a file name", id)
	}
	return nil
}

// maxSocketPath is the smallest sun_path in use (104 bytes on macOS, 108
// on Linux and Windows), less the terminating NUL.
const maxSocketPath = 103

func checkSocketPath(p string) error {
	if len(p) > maxSocketPath {
		return fmt.Errorf("single instance: socket path too long (%d bytes, at most %d): %s", len(p), maxSocketPath, p)
	}
	return nil
}
