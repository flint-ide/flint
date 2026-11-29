//go:build windows

package conpty

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ErrUnavailable is returned by Start on a Windows without pseudo-consoles.
var ErrUnavailable = errors.New("terminals need Windows 10 1809 or later")

// Available reports whether this Windows has pseudo-consoles.
func Available() bool {
	return windows.NewLazySystemDLL("kernel32.dll").NewProc("CreatePseudoConsole").Find() == nil
}

// Console is a program running in a pseudo-console, with its job.
type Console struct {
	pc    windows.Handle // the pseudo-console
	jobMu sync.RWMutex   // guards job: Kill holds it shared, Close takes it to close the handle
	job   windows.Handle
	proc  windows.Handle
	pid   int

	in, out windows.Handle // our ends: the console's input, its output
	readMu  sync.Mutex     // held while a Read is in progress
	writeMu sync.Mutex
	closing atomic.Bool

	exited   chan struct{} // closed once code is set
	code     int
	pcMu     sync.Mutex // guards pc against use after ClosePseudoConsole
	pcClosed bool
	closeMu  sync.Once
}

// Start runs argv[0] (an absolute path) with args in a new pseudo-console of
// cols×rows, in dir, with env ("NAME=value"), inside a job object of its own.
// The process is created suspended and put in the job before it runs, so no
// child of it can escape the job.
func Start(argv []string, dir string, env []string, cols, rows int) (*Console, error) {
	if len(argv) == 0 || !filepath.IsAbs(argv[0]) {
		return nil, errors.New("conpty: the program must be an absolute path")
	}
	if !Available() {
		return nil, ErrUnavailable
	}
	block, err := environmentBlock(env)
	if err != nil {
		return nil, err
	}
	cmdLine, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(argv))
	if err != nil {
		return nil, err
	}
	appName, err := windows.UTF16PtrFromString(argv[0])
	if err != nil {
		return nil, err
	}
	var dirPtr *uint16
	if dir != "" {
		if dirPtr, err = windows.UTF16PtrFromString(dir); err != nil {
			return nil, err
		}
	}

	c := &Console{exited: make(chan struct{})}
	var undo []func() // reverse order on failure
	fail := func(err error) (*Console, error) {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
		return nil, err
	}

	// Two anonymous pipes: the console reads inRead and writes outWrite.
	var inRead, inWrite, outRead, outWrite windows.Handle
	if err := windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return fail(fmt.Errorf("conpty: create pipe: %w", err))
	}
	undo = append(undo, func() { windows.CloseHandle(inRead); windows.CloseHandle(inWrite) })
	if err := windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		return fail(fmt.Errorf("conpty: create pipe: %w", err))
	}
	undo = append(undo, func() { windows.CloseHandle(outRead); windows.CloseHandle(outWrite) })

	if err := windows.CreatePseudoConsole(coord(cols, rows), inRead, outWrite, 0, &c.pc); err != nil {
		return fail(fmt.Errorf("conpty: create pseudo console: %w", err))
	}
	// The console holds its own copies; ours must go so EOF can be seen.
	windows.CloseHandle(inRead)
	windows.CloseHandle(outWrite)
	undo = []func(){
		func() { windows.ClosePseudoConsole(c.pc) },
		func() { windows.CloseHandle(inWrite); windows.CloseHandle(outRead) },
	}

	job, err := newJob()
	if err != nil {
		return fail(err)
	}
	c.job = job
	undo = append(undo, func() { windows.CloseHandle(job) })

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return fail(fmt.Errorf("conpty: attribute list: %w", err))
	}
	defer attrs.Delete()
	pcValue := *(*unsafe.Pointer)(unsafe.Pointer(&c.pc)) // the attribute is the HPCON itself
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, pcValue, unsafe.Sizeof(c.pc)); err != nil {
		return fail(fmt.Errorf("conpty: pseudo console attribute: %w", err))
	}

	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES // null handles: not Flint's own console
	si.ProcThreadAttributeList = attrs.List()
	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)
	if err := windows.CreateProcess(appName, cmdLine, nil, nil, false, flags, &block[0], dirPtr,
		(*windows.StartupInfo)(unsafe.Pointer(&si)), &pi); err != nil {
		return fail(fmt.Errorf("start %s: %w", argv[0], err))
	}
	if err := windows.AssignProcessToJobObject(job, pi.Process); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		windows.CloseHandle(pi.Thread)
		windows.CloseHandle(pi.Process)
		return fail(fmt.Errorf("conpty: put %s in its job: %w", argv[0], err))
	}
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		_ = windows.TerminateJobObject(job, 1)
		windows.CloseHandle(pi.Thread)
		windows.CloseHandle(pi.Process)
		return fail(fmt.Errorf("conpty: resume %s: %w", argv[0], err))
	}
	windows.CloseHandle(pi.Thread)

	c.proc, c.pid, c.in, c.out = pi.Process, int(pi.ProcessId), inWrite, outRead
	go c.watch()
	return c, nil
}

func coord(cols, rows int) windows.Coord {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	return windows.Coord{X: int16(min(cols, 32767)), Y: int16(min(rows, 32767))}
}

func newJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("conpty: create job: %w", err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	// Closing the job ends what is left in it; BREAKAWAY_OK lets a program that
	// explicitly asks to leave (the Windows nohup) do so.
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return 0, fmt.Errorf("conpty: configure job: %w", err)
	}
	return job, nil
}

// watch waits for the process, records its exit code and closes the
// pseudo-console: ConPTY keeps its output pipe open after the program ended,
// and Read sees EOF only after that. Before Windows 11 24H2 ClosePseudoConsole
// blocks until the output has been read, which the reader does meanwhile.
func (c *Console) watch() {
	_, _ = windows.WaitForSingleObject(c.proc, windows.INFINITE)
	var code uint32
	if err := windows.GetExitCodeProcess(c.proc, &code); err != nil {
		c.code = -1
	} else {
		c.code = int(int32(code))
	}
	close(c.exited)
	c.closePseudoConsole()
}

func (c *Console) closePseudoConsole() {
	c.pcMu.Lock()
	if c.pcClosed {
		c.pcMu.Unlock()
		return
	}
	c.pcClosed = true
	c.pcMu.Unlock()
	// Outside the lock: before Windows 11 24H2 this blocks until the output is read.
	windows.ClosePseudoConsole(c.pc)
}

// Read is the console's output (UTF-8 with VT sequences); io.EOF once the
// program has exited and its output is drained, or after Close.
func (c *Console) Read(p []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	if c.closing.Load() {
		return 0, io.EOF
	}
	var n uint32
	err := windows.ReadFile(c.out, p, &n, nil)
	if err != nil {
		if n > 0 {
			return int(n), nil
		}
		switch err {
		case windows.ERROR_BROKEN_PIPE, windows.ERROR_PIPE_NOT_CONNECTED, windows.ERROR_OPERATION_ABORTED, windows.ERROR_HANDLE_EOF:
			return 0, io.EOF
		}
		return 0, err
	}
	return int(n), nil
}

// Write is input to the program; "\x03" is Ctrl+C.
func (c *Console) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closing.Load() {
		return 0, io.ErrClosedPipe
	}
	total := 0
	for len(p) > 0 {
		var n uint32
		if err := windows.WriteFile(c.in, p, &n, nil); err != nil {
			return total, err
		}
		total += int(n)
		p = p[n:]
	}
	return total, nil
}

// Resize changes the console's size.
func (c *Console) Resize(cols, rows int) error {
	c.pcMu.Lock()
	defer c.pcMu.Unlock()
	if c.pcClosed {
		return errors.New("conpty: the console has closed")
	}
	return windows.ResizePseudoConsole(c.pc, coord(cols, rows))
}

// Pid is the program's process id.
func (c *Console) Pid() int { return c.pid }

// Wait returns the program's exit code once it has ended.
func (c *Console) Wait() (int, error) {
	<-c.exited
	return c.code, nil
}

// HangUp closes the pseudo-console: the console host sends CTRL_CLOSE_EVENT
// to every program attached to it, Windows' SIGHUP from a closed terminal.
func (c *Console) HangUp() { go c.closePseudoConsole() }

// Kill ends every process in the console's job. Once Close has begun it does
// nothing: Close ends the job itself and then closes its handle, which a late
// Kill must not use (the handle could even have been reused for another
// object). The job handle is held shared across the check and the call, and
// Close takes it exclusively to close the handle.
func (c *Console) Kill() error {
	c.jobMu.RLock()
	defer c.jobMu.RUnlock()
	if c.closing.Load() || c.job == 0 {
		return nil
	}
	return windows.TerminateJobObject(c.job, 1)
}

// kill ends the job for Close, which has set closing and not yet closed it.
func (c *Console) kill() error {
	c.jobMu.RLock()
	defer c.jobMu.RUnlock()
	if c.job == 0 {
		return nil
	}
	return windows.TerminateJobObject(c.job, 1)
}

// Exited is closed once the program has ended.
func (c *Console) Exited() <-chan struct{} { return c.exited }

// Close ends what is left of the job and releases every handle.
func (c *Console) Close() error {
	c.closeMu.Do(func() {
		c.closing.Store(true)
		go c.closePseudoConsole()
		_ = c.kill()
		<-c.exited // the process was just killed
		// A pending Read or Write is cancelled, then the handles can go.
		for _, side := range []struct {
			h  windows.Handle
			mu *sync.Mutex
		}{{c.out, &c.readMu}, {c.in, &c.writeMu}} {
			for !side.mu.TryLock() {
				_ = windows.CancelIoEx(side.h, nil)
				time.Sleep(5 * time.Millisecond)
			}
			windows.CloseHandle(side.h)
			side.mu.Unlock()
		}
		windows.CloseHandle(c.proc)
		c.jobMu.Lock()
		windows.CloseHandle(c.job) // last: KILL_ON_JOB_CLOSE ends any leftover
		c.job = 0
		c.jobMu.Unlock()
	})
	return nil
}

// Processes lists the live processes of the console's job.
func (c *Console) Processes() ([]Proc, error) {
	c.jobMu.RLock()
	var ids []uint32
	var err error
	if c.job != 0 {
		ids, err = jobPIDs(c.job)
	}
	c.jobMu.RUnlock()
	if err != nil {
		return nil, err
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	want := map[uint32]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []Proc
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if !want[e.ProcessID] {
			continue
		}
		out = append(out, Proc{
			PID: int(e.ProcessID), PPID: int(e.ParentProcessID),
			Exe:   strings.ToLower(windows.UTF16ToString(e.ExeFile[:])),
			Start: startTime(e.ProcessID),
		})
	}
	return out, nil
}

// jobPIDs is QueryInformationJobObject(JobObjectBasicProcessIdList).
func jobPIDs(job windows.Handle) ([]uint32, error) {
	capacity := 64
	for {
		// JOBOBJECT_BASIC_PROCESS_ID_LIST: two counts, then the ids.
		buf := make([]uintptr, 2*8/int(unsafe.Sizeof(uintptr(0)))+capacity)
		var ret uint32
		err := windows.QueryInformationJobObject(job, windows.JobObjectBasicProcessIdList,
			uintptr(unsafe.Pointer(&buf[0])), uint32(len(buf))*uint32(unsafe.Sizeof(uintptr(0))), &ret)
		hdr := (*[2]uint32)(unsafe.Pointer(&buf[0]))
		if err != nil && err != windows.ERROR_MORE_DATA {
			return nil, err
		}
		assigned, inList := int(hdr[0]), int(hdr[1])
		if err == windows.ERROR_MORE_DATA || inList < assigned {
			capacity = assigned + 16
			continue
		}
		ids := make([]uint32, 0, inList)
		list := unsafe.Slice((*uintptr)(unsafe.Add(unsafe.Pointer(&buf[0]), 8)), inList)
		for _, id := range list {
			ids = append(ids, uint32(id))
		}
		return ids, nil
	}
}

func startTime(pid uint32) uint64 {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	var create, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &create, &exit, &kernel, &user); err != nil {
		return 0
	}
	return uint64(create.HighDateTime)<<32 | uint64(create.LowDateTime)
}
