package host

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync/atomic"
	"time"

	"flint/internal/extensions/manifest"
	"flint/internal/extensions/sandbox"
	"flint/internal/jsonrpc"
	"flint/internal/proctree"
	"flint/internal/shellenv"
	"runtime"
)

// Limits on a process's output.
const (
	// maxOutputRate over rateWindow seconds stops a process that floods stdout.
	maxOutputRate = 8 << 20
	rateWindow    = 5
	// maxLogLine truncates a stderr line.
	maxLogLine = 2000
)

// proc is a running extension process and its connection.
type proc struct {
	cmd      *exec.Cmd
	conn     *jsonrpc.Conn
	stdin    *os.File
	exited   chan struct{}
	stopping atomic.Bool
	// confined is the process's sandbox; nil when it runs unconfined.
	confined *confined
}

func (p *proc) hasExited() bool {
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}

// start runs the program in its own process group with a minimal
// environment, then completes the initialize handshake.
func (e *ext) start() (*proc, error) {
	if err := checkUnconfined(); err != nil {
		return nil, err
	}
	path, args, err := e.m.Program(e.dir)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = e.dir
	data, err := e.dataDir()
	if err != nil {
		return nil, err
	}
	cmd.Env = append(e.h.o.Environ(), "FLINT_EXTENSION_ID="+e.id, "FLINT_EXTENSION_DIR="+e.dir, "FLINT_EXTENSION_DATA="+data, "FLINT_VERSION="+e.h.o.App.Version())
	// run.env: the user's values of the variables the manifest names, from
	// Flint's environment or the login shell's (Environ waited for it).
	for _, name := range e.m.Run.Env {
		if v, ok := shellenv.Lookup(name); ok {
			cmd.Env = append(cmd.Env, name+"="+v)
		}
	}
	// The sandbox, when the manifest declares one: cmd becomes Flint's
	// launcher, which confines itself and then runs the program (sandbox.go).
	box, err := e.confine(cmd)
	if err != nil {
		return nil, err
	}
	proctree.Isolate(cmd)
	inR, inW, err := os.Pipe()
	if err != nil {
		box.cleanup()
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		box.cleanup()
		closeAll(inR, inW)
		return nil, err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		box.cleanup()
		closeAll(inR, inW, outR, outW)
		return nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, errW
	err = cmd.Start()
	closeAll(inR, outW, errW) // the child has its copies
	if err != nil {
		box.cleanup()
		closeAll(inW, outR, errR)
		return nil, err
	}
	p := &proc{cmd: cmd, stdin: inW, exited: make(chan struct{}), confined: box}
	p.conn = jsonrpc.New(inW, jsonrpc.Options{
		OnRequest: e.handle,
		OnNotify:  e.notified,
		MaxRate:   maxOutputRate, RateWindow: rateWindow,
	})
	e.log.add("flint", fmt.Sprintf("started %s (pid %d)", path, cmd.Process.Pid))
	go e.copyStderr(errR)
	go func() {
		err := p.conn.Serve(outR)
		_ = outR.Close()
		if !errors.Is(err, io.EOF) && !p.stopping.Load() {
			e.log.add("flint", "protocol error: "+err.Error())
			_ = proctree.Kill(cmd.Process)
		}
	}()
	go func() {
		werr := cmd.Wait()
		_ = proctree.Kill(cmd.Process) // what it left behind in its group
		box.cleanup()
		reason := "exit status 0"
		if werr != nil {
			reason = werr.Error()
		}
		if cerr := p.conn.Err(); cerr != nil && !errors.Is(cerr, io.EOF) && !errors.Is(cerr, jsonrpc.ErrClosed) {
			reason = cerr.Error()
		}
		p.conn.Close(fmt.Errorf("%s stopped (%s)", e.name(), reason))
		_ = inW.Close()
		// Record the exit before announcing it, so whoever waits in stop
		// sees the extension stopped, not still running.
		e.exited(p, reason)
		close(p.exited)
	}()
	if err := e.initialize(p); err != nil {
		p.stop(e.h.o.StopTimeout)
		return nil, err
	}
	return p, nil
}

func (e *ext) initialize(p *proc) error {
	ctx, cancel := context.WithTimeout(context.Background(), e.h.o.InitTimeout)
	defer cancel()
	var res struct {
		Contract int `json:"contract"`
	}
	if err := p.conn.Call(ctx, "initialize", e.initializeParams(), &res); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("no answer to initialize within %s", e.h.o.InitTimeout)
		}
		return fmt.Errorf("initialize: %w", err)
	}
	if res.Contract != 0 && res.Contract != manifest.Contract {
		return fmt.Errorf("it speaks extension contract %d; this Flint supports %d", res.Contract, manifest.Contract)
	}
	return p.conn.Notify("initialized", struct{}{})
}

// stop asks the process to shut down, closes its input and kills its
// process group if it is still there after timeout.
func (p *proc) stop(timeout time.Duration) {
	if !p.stopping.CompareAndSwap(false, true) {
		<-p.exited
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_ = p.conn.Call(ctx, "shutdown", struct{}{}, nil)
	_ = p.stdin.Close()
	select {
	case <-p.exited:
		return
	case <-ctx.Done():
	}
	_ = proctree.Kill(p.cmd.Process)
	<-p.exited
}

// copyStderr keeps the process's stderr in its log, line by line, cut at
// maxLogLine.
func (e *ext) copyStderr(r *os.File) {
	defer r.Close()
	br := bufio.NewReaderSize(r, maxLogLine)
	for {
		line, err := br.ReadSlice('\n')
		if len(line) > 0 {
			if errors.Is(err, bufio.ErrBufferFull) {
				e.log.add("stderr", string(line)+" …")
				for errors.Is(err, bufio.ErrBufferFull) { // drop the rest of the line
					_, err = br.ReadSlice('\n')
				}
			} else {
				e.log.add("stderr", string(line))
			}
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return
		}
	}
}

func closeAll(files ...*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}

// envKeep are the variables an extension inherits; everything else (tokens,
// agent keys, Flint's own variables) stays out.
func envKeep(goos string) []string {
	if goos == "windows" {
		// Without SystemRoot many Windows programs (Go's and Node's
		// networking among them) fail. Names are case-insensitive there.
		return []string{
			"Path", "PATHEXT", "SystemRoot", "windir", "SystemDrive", "ComSpec", "USERPROFILE", "APPDATA", "LOCALAPPDATA",
			"ProgramData", "ProgramFiles", "ProgramFiles(x86)", "TEMP", "TMP", "USERNAME", "PROCESSOR_ARCHITECTURE",
			"NUMBER_OF_PROCESSORS", "OS", "TZ", "LANG",
			"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY",
		}
	}
	return []string{
		"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "TZ", "LANG", "LC_ALL", "LC_CTYPE",
		"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy",
	}
}

// MinimalEnv is the environment extensions get: envKeep from Flint's own.
func MinimalEnv() []string {
	var out []string
	for _, k := range envKeep(runtime.GOOS) {
		if v, ok := os.LookupEnv(k); ok {
			out = append(out, k+"="+v)
		}
	}
	return out
}

// loginEnv is MinimalEnv once the login-shell PATH is imported.
func loginEnv() []string {
	shellenv.Wait()
	return MinimalEnv()
}

// checkUnconfined is a variable so a test can make the system refuse.
var checkUnconfined = func() error { return sandbox.CheckUnconfined(sandbox.KindExtensions) }
