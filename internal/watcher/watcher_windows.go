//go:build windows

package watcher

import (
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// bufferSize holds the changes between two reads of one root. 64 KiB is the
// most a network share accepts; when more changes at once, the system says so
// and Options.Lost asks for a reload.
const bufferSize = 64 << 10

const notifyMask = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
	windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_LAST_WRITE

// Watcher streams changes with ReadDirectoryChangesW: one recursive
// subscription per root.
type Watcher struct {
	deb   *debouncer
	lost  func()
	trees []*tree
	wg    sync.WaitGroup
}

// tree is the subscription to one root.
type tree struct {
	root   string // as the caller named it
	handle windows.Handle
	event  windows.Handle
	// The kernel writes into both while a read is pending, so they live as
	// long as the loop does.
	buf []byte
	ov  windows.Overlapped

	mu     sync.Mutex
	closed bool
}

// Watch reports changed absolute paths under any of roots to onChange
// (batched). A root is one recursive subscription, so Options.Skip and
// Options.Limit don't apply; Options.Lost does.
func Watch(roots []string, onChange func(paths []string), opts Options) (*Watcher, error) {
	w := &Watcher{deb: newDebouncer(onChange), lost: opts.Lost}
	for _, root := range roots {
		t, err := openTree(root)
		if err != nil {
			w.Close()
			return nil, fmt.Errorf("watch %s: %w", root, err)
		}
		w.trees = append(w.trees, t)
		w.wg.Go(func() { w.loop(t) })
	}
	return w, nil
}

// openTree subscribes to root; the first read is already pending when it
// returns, so nothing that changes from then on is missed.
func openTree(root string) (*tree, error) {
	name, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil, err
	}
	t := &tree{root: filepath.Clean(root), buf: make([]byte, bufferSize)}
	// Sharing everything lets other programs rename and delete inside root.
	t.handle, err = windows.CreateFile(name, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, err
	}
	if t.event, err = windows.CreateEvent(nil, 1, 0, nil); err == nil {
		t.ov.HEvent = t.event
		err = t.read()
	}
	if err != nil {
		t.release()
		return nil, err
	}
	return t, nil
}

var errClosed = errors.New("closed")

// read asks for the next batch. It holds the lock, so a read is never started
// after stop cancelled the pending one.
func (t *tree) read() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return errClosed
	}
	return windows.ReadDirectoryChanges(t.handle, &t.buf[0], uint32(len(t.buf)), true, notifyMask, nil, &t.ov, 0)
}

// stop cancels the pending read, which ends the loop.
func (t *tree) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	_ = windows.CancelIoEx(t.handle, &t.ov)
}

func (t *tree) release() {
	_ = windows.CloseHandle(t.handle)
	if t.event != 0 {
		_ = windows.CloseHandle(t.event)
	}
}

func (w *Watcher) loop(t *tree) {
	defer t.release()
	for {
		var n uint32
		err := windows.GetOverlappedResult(t.handle, &t.ov, &n, true)
		overflow := err == nil && n == 0 || errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR)
		switch {
		case errors.Is(err, windows.ERROR_OPERATION_ABORTED):
			return
		case err != nil && !overflow:
			// The root was deleted, or its drive is gone.
			slog.Warn("watcher stopped", "error", err)
			return
		case overflow:
			if w.lost != nil {
				w.lost()
			}
		default:
			w.deb.add(changedPaths(t.root, t.buf[:n])...)
		}
		if err := t.read(); err != nil {
			if !errors.Is(err, errClosed) {
				slog.Warn("watcher stopped", "error", err)
			}
			return
		}
	}
}

// changedPaths reads the FILE_NOTIFY_INFORMATION records in buf: each names a
// path relative to root.
func changedPaths(root string, buf []byte) []string {
	const header = unsafe.Offsetof(windows.FileNotifyInformation{}.FileName)
	var out []string
	for off := uintptr(0); off+header <= uintptr(len(buf)); {
		rec := (*windows.FileNotifyInformation)(unsafe.Pointer(&buf[off]))
		size := uintptr(rec.FileNameLength)
		if off+header+size > uintptr(len(buf)) {
			break
		}
		if name := windows.UTF16ToString(unsafe.Slice(&rec.FileName, size/2)); name != "" {
			out = append(out, filepath.Join(root, name))
		}
		if rec.NextEntryOffset == 0 {
			break
		}
		off += uintptr(rec.NextEntryOffset)
	}
	return out
}

// Close stops watching; pending events are dropped.
func (w *Watcher) Close() {
	w.deb.close()
	for _, t := range w.trees {
		t.stop()
	}
	w.wg.Wait()
}
