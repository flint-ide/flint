//go:build windows

package winpipe

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var nameSeq int

func testName(t *testing.T) string {
	t.Helper()
	nameSeq++
	return fmt.Sprintf(`\\.\pipe\flint-winpipe-test-%d-%d-%d`, os.Getpid(), time.Now().UnixNano(), nameSeq)
}

func listen(t *testing.T) *Listener {
	t.Helper()
	l, err := Listen(testName(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func dial(t *testing.T, l *Listener) *Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Dial(ctx, l.name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestRoundTrip(t *testing.T) {
	l := listen(t)
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			accepted <- nil
			return
		}
		accepted <- c
	}()
	client := dial(t, l)
	server := <-accepted
	if server == nil {
		t.Fatal("accept failed")
	}
	defer server.Close()

	if _, err := io.WriteString(client, `{"hello":1}`+"\n"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(server).ReadString('\n')
	if err != nil || line != `{"hello":1}`+"\n" {
		t.Fatalf("server read %q, %v", line, err)
	}
	if _, err := io.WriteString(server, "pong\n"); err != nil {
		t.Fatal(err)
	}
	line, err = bufio.NewReader(client).ReadString('\n')
	if err != nil || line != "pong\n" {
		t.Fatalf("client read %q, %v", line, err)
	}
	if got := server.(*Conn).PeerPID(); got != os.Getpid() {
		t.Errorf("server's peer pid = %d, want %d", got, os.Getpid())
	}
	if got := client.PeerPID(); got != os.Getpid() {
		t.Errorf("client's peer pid = %d, want %d", got, os.Getpid())
	}
	if client.RemoteAddr().String() != l.name || l.Addr().Network() != "pipe" {
		t.Errorf("addresses: %v %v", client.RemoteAddr(), l.Addr())
	}

	// A read deadline ends a read that has nothing to read.
	_ = client.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	_, err = client.Read(make([]byte, 1))
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Errorf("read past the deadline = %v, want a timeout", err)
	}
	_ = client.SetReadDeadline(time.Time{})

	// Close ends a pending read.
	pending := make(chan error, 1)
	go func() {
		_, err := server.Read(make([]byte, 1))
		pending <- err
	}()
	time.Sleep(50 * time.Millisecond)
	server.Close()
	select {
	case err := <-pending:
		if err == nil {
			t.Error("a closed conn's read succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not end the pending read")
	}
	// The peer sees EOF.
	if _, err := client.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("client read after the server closed = %v, want EOF", err)
	}
}

func TestCloseEndsPendingAccept(t *testing.T) {
	l := listen(t)
	done := make(chan error, 1)
	go func() {
		_, err := l.Accept()
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	l.Close()
	select {
	case err := <-done:
		if !errors.Is(err, net.ErrClosed) {
			t.Errorf("Accept after Close = %v, want net.ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not end the pending Accept")
	}
	if _, err := Dial(context.Background(), l.name); !errors.Is(err, ErrNotRunning) {
		t.Errorf("Dial after Close = %v, want ErrNotRunning", err)
	}
}

func TestOneOwner(t *testing.T) {
	l := listen(t)
	if second, err := Listen(l.name); err == nil {
		second.Close()
		t.Fatal("a second Listen on the same name succeeded")
	}
}

func TestDialNobodyListens(t *testing.T) {
	_, err := Dial(context.Background(), testName(t))
	if !errors.Is(err, ErrNotRunning) {
		t.Errorf("Dial = %v, want ErrNotRunning", err)
	}
}

func TestDescriptor(t *testing.T) {
	l := listen(t)
	sd, err := windows.GetSecurityInfo(l.pending, windows.SE_KERNEL_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.LABEL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	me, _ := CurrentUser()
	if owner, _, err := sd.Owner(); err != nil || !owner.Equals(me) {
		t.Errorf("owner = %v, %v; want %v", owner, err, me)
	}
	if control, _, _ := sd.Control(); control&windows.SE_DACL_PROTECTED == 0 {
		t.Error("the DACL is not protected")
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		t.Fatalf("DACL: %v, %v", dacl, err)
	}
	system, _ := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	var sids []*windows.SID
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			t.Fatal(err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			t.Errorf("ACE %d is not an allow entry", i)
		}
		sids = append(sids, (*windows.SID)(unsafe.Pointer(&ace.SidStart)))
	}
	if len(sids) != 2 || !((sids[0].Equals(me) && sids[1].Equals(system)) || (sids[1].Equals(me) && sids[0].Equals(system))) {
		t.Errorf("DACL allows %v, want exactly the user and SYSTEM", sids)
	}
	if s := sd.String(); !strings.Contains(s, "(ML;;NW;;;") {
		t.Errorf("no mandatory label in %s", s)
	}
}

// impersonate runs f on a locked thread under tok.
func impersonate(t *testing.T, tok windows.Token, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := windows.SetThreadToken(nil, tok); err != nil {
			t.Errorf("SetThreadToken: %v", err)
			return
		}
		defer windows.RevertToSelf()
		f()
	}()
	<-done
}

// Another user is refused by the kernel at open: the anonymous token is nobody
// the DACL names.
func TestAnotherSIDIsRefused(t *testing.T) {
	l := listen(t)
	done := make(chan struct{})
	var skip string
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		th, _ := windows.GetCurrentThread()
		r, _, err := windows.NewLazySystemDLL("advapi32.dll").NewProc("ImpersonateAnonymousToken").Call(uintptr(th))
		if r == 0 {
			skip = fmt.Sprintf("cannot impersonate the anonymous token: %v", err)
			return
		}
		defer windows.RevertToSelf()
		_, derr := Dial(context.Background(), l.name)
		if !errors.Is(derr, windows.ERROR_ACCESS_DENIED) {
			t.Errorf("Dial as anonymous = %v, want access denied", derr)
		}
	}()
	<-done
	if skip != "" {
		t.Skip(skip)
	}
}

// A process of a lower integrity level cannot write to the pipe.
func TestLowerIntegrityIsRefused(t *testing.T) {
	l := listen(t)
	var tok windows.Token
	if err := windows.DuplicateTokenEx(windows.GetCurrentProcessToken(), 0x02000000, nil, windows.SecurityImpersonation, windows.TokenImpersonation, &tok); err != nil {
		t.Skipf("cannot duplicate the token: %v", err)
	}
	defer tok.Close()
	low, err := windows.StringToSid("S-1-16-4096")
	if err != nil {
		t.Fatal(err)
	}
	tml := windows.Tokenmandatorylabel{Label: windows.SIDAndAttributes{Sid: low, Attributes: 0x20}} // SE_GROUP_INTEGRITY
	if err := windows.SetTokenInformation(tok, windows.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&tml)), tml.Size()); err != nil {
		t.Skipf("cannot lower the token's integrity: %v", err)
	}
	impersonate(t, tok, func() {
		if _, err := Dial(context.Background(), l.name); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Errorf("Dial at low integrity = %v, want access denied", err)
		}
	})
}

// More clients than a small server's connections: the accept loop never
// leaves the name without an instance.
func TestManyClients(t *testing.T) {
	l := listen(t)
	var served sync.WaitGroup
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			served.Add(1)
			go func() {
				defer served.Done()
				defer c.Close()
				buf := make([]byte, 1)
				if _, err := io.ReadFull(c, buf); err == nil {
					_, _ = c.Write(buf)
				}
			}()
		}
	}()
	var wg sync.WaitGroup
	errs := make(chan error, 17)
	for i := 0; i < 17; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			c, err := Dial(ctx, l.name)
			if err != nil {
				errs <- err
				return
			}
			defer c.Close()
			if _, err := c.Write([]byte("x")); err != nil {
				errs <- err
				return
			}
			buf := make([]byte, 1)
			if _, err := io.ReadFull(c, buf); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	l.Close()
	served.Wait()
}

func TestListenRefusesAForeignName(t *testing.T) {
	if _, err := Listen(`\\server\pipe\x`); err == nil {
		t.Error("a name on another machine was accepted")
	}
}
