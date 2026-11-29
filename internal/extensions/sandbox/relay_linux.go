package sandbox

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// The relay of LinuxRules.Forward (docs/design/agent-network.md): the
// computer's loopback ports a confined agent may reach from its private
// network namespace. Stage 2 listens on 127.0.0.1:<port> inside the
// namespace and passes the listening sockets to stage 1 over a socket pair
// (SCM_RIGHTS) before it confines itself and runs the agent; a socket stays
// in the namespace it was made in, whoever holds it, so stage 1 accepts the
// agent's connections in the namespace and dials the same port on the
// computer's own loopback. The agent holds neither the listeners nor the
// pair, so it can neither impersonate the proxy (the ports stay taken) nor
// reach any other port of the computer.

// relayFD is the socket pair's end in stage 2 (the first ExtraFile).
const relayFD = 3

// maxRelayed bounds the connections stage 1 relays at once.
const maxRelayed = 64

// relayDialTimeout bounds stage 1's connect to the computer's port.
const relayDialTimeout = 10 * time.Second

// relayFailure starts the launcher's failures of the relay.
const relayFailure = "its own loopback: no relay"

// newRelayPair makes the socket pair: the parent's end for stage 1, the
// child's for stage 2 (not close-on-exec: it is passed as ExtraFiles).
func newRelayPair() (parent, child *os.File, err error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	return os.NewFile(uintptr(fds[0]), "relay-parent"), os.NewFile(uintptr(fds[1]), "relay-child"), nil
}

// sendListeners is stage 2's part: it listens on each port of its own
// loopback, sends the sockets in one message and closes them and the pair.
// The listeners it made are closed here, but stage 1 holds them.
func sendListeners(ports []int) error {
	if _, err := unix.FcntlInt(relayFD, unix.F_GETFD, 0); err != nil {
		return errors.New("no way to stage 1")
	}
	pair := os.NewFile(relayFD, "relay")
	defer pair.Close()
	var files []*os.File
	defer func() {
		for _, f := range files {
			f.Close()
		}
	}()
	for _, port := range ports {
		ln, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			return err
		}
		f, err := ln.(*net.TCPListener).File()
		ln.Close()
		if err != nil {
			return err
		}
		files = append(files, f)
	}
	fds := make([]int, len(files))
	for i, f := range files {
		fds[i] = int(f.Fd())
	}
	return unix.Sendmsg(relayFD, []byte{0}, unix.UnixRights(fds...), nil, 0)
}

// receiveListeners is stage 1's part: the listening sockets stage 2 sent.
func receiveListeners(pair *os.File, want int) ([]net.Listener, error) {
	buf, oob := make([]byte, 1), make([]byte, unix.CmsgSpace(4*want))
	_, oobn, _, _, err := unix.Recvmsg(int(pair.Fd()), buf, oob, unix.MSG_CMSG_CLOEXEC)
	if err != nil {
		return nil, err
	}
	msgs, err := unix.ParseSocketControlMessage(oob[:oobn])
	if err != nil {
		return nil, err
	}
	var files []*os.File
	for _, m := range msgs {
		fds, err := unix.ParseUnixRights(&m)
		if err != nil {
			return nil, err
		}
		for _, fd := range fds {
			files = append(files, os.NewFile(uintptr(fd), "listener"))
		}
	}
	closeAll := func() {
		for _, f := range files {
			f.Close()
		}
	}
	if len(files) != want {
		closeAll()
		return nil, fmt.Errorf("%d listeners, wanted %d", len(files), want)
	}
	lns := make([]net.Listener, want)
	for i, f := range files {
		ln, err := net.FileListener(f)
		f.Close()
		if err != nil {
			closeAll()
			return nil, err
		}
		lns[i] = ln
	}
	return lns, nil
}

// relay accepts on each listener and copies to the same port on the
// computer's loopback, at most maxRelayed connections at once.
func relay(lns []net.Listener, ports []int) {
	slots := make(chan struct{}, maxRelayed)
	for i, ln := range lns {
		target := net.JoinHostPort("127.0.0.1", strconv.Itoa(ports[i]))
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				select {
				case slots <- struct{}{}:
				default:
					c.Close()
					continue
				}
				go func() {
					defer func() { <-slots }()
					relayOne(c, target)
				}()
			}
		}()
	}
}

func relayOne(c net.Conn, target string) {
	defer c.Close()
	up, err := net.DialTimeout("tcp4", target, relayDialTimeout)
	if err != nil {
		return
	}
	defer up.Close()
	var wg sync.WaitGroup
	wg.Add(2)
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if t, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = t.CloseWrite()
		} else {
			_ = dst.Close()
		}
	}
	go cp(c, up)
	go cp(up, c)
	wg.Wait()
}
