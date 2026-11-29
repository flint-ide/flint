// Package remotefs serves the files, search and git methods of a remote
// workspace's daemon (docs/design/remote-workspaces-files.md): the folder's
// file tree, reads and versioned writes, search, and git status, show and
// commit, all inside one of the session's folders. It is pure: no socket and
// nothing of package main; the session (internal/remotesession) decodes and
// checks the requests, and this package resolves every path on this machine.
//
// Every path is relative to a folder and is resolved by hand, one name at a
// time, following symbolic links only while they stay inside the folder and
// never through ".git"; the file system calls then go through an os.Root, so a
// link swapped in meanwhile cannot lead out either. Only regular files are
// read or written, a FIFO is never opened blocking, and a save replaces the
// file (a hard link is replaced, never written through).
package remotefs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"

	"flint/internal/remoteproto"
)

// Config makes an FS.
type Config struct {
	// Trusted reports a folder that is not in Restricted Mode.
	Trusted func(folder string) bool
}

// FS serves the methods.
type FS struct {
	cfg Config

	mu       sync.Mutex
	resolved map[string]string // folder -> what it resolved to when first used
}

// New makes an FS.
func New(cfg Config) *FS { return &FS{cfg: cfg, resolved: map[string]string{}} }

// Error is a refusal with the JSON-RPC code the session answers with.
type Error struct {
	Code    int
	Message string
	Version *remoteproto.Version
}

func (e *Error) Error() string { return e.Message }

// RPC is the code and data of the JSON-RPC error the session answers with.
func (e *Error) RPC() (int, any) {
	if e.Version != nil {
		return e.Code, e.Version
	}
	return e.Code, nil
}

func refuse(format string, args ...any) *Error {
	return &Error{Code: remoteproto.CodeRefused, Message: fmt.Sprintf(format, args...)}
}

// errOutside is resolve's refusal: the path leaves the folder or enters .git.
var errOutside = errors.New("outside the folder")

// fail turns a file system error into a sentence without absolute paths.
func fail(what string, err error) error {
	var re *Error
	switch {
	case errors.As(err, &re):
		return err
	case errors.Is(err, errOutside):
		return refuse("%s: outside the folder", what)
	case errors.Is(err, fs.ErrNotExist):
		return refuse("%s: no such file", what)
	case errors.Is(err, fs.ErrPermission):
		return refuse("%s: permission denied", what)
	case errors.Is(err, syscall.ELOOP):
		return refuse("%s: leads outside the folder or through too many links", what)
	}
	return fmt.Errorf("%s failed", what)
}

// open opens folder as a root. The folder must be a directory that still
// resolves to what it resolved to when it was first used.
func (f *FS) open(folder string) (*os.Root, string, error) {
	if !filepath.IsAbs(folder) {
		return nil, "", refuse("not a folder of this daemon")
	}
	real, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return nil, "", fail("the folder", err)
	}
	f.mu.Lock()
	first, seen := f.resolved[folder]
	if !seen {
		f.resolved[folder] = real
		first = real
	}
	f.mu.Unlock()
	if first != real {
		return nil, "", refuse("the folder moved since the session began")
	}
	root, err := os.OpenRoot(real)
	if err != nil {
		return nil, "", fail("the folder", err)
	}
	return root, real, nil
}

const maxLinks = 8

// resolve follows path inside root by hand: symbolic links are followed up
// to maxLinks of them, their targets must be relative, stay inside the folder
// and not pass through .git. It returns the path without links ("." for the
// folder) and its Lstat. A missing last element is that error.
func resolve(root *os.Root, path string) (string, fs.FileInfo, error) {
	queue := []string{}
	if path != "" {
		queue = strings.Split(path, "/")
	}
	var cur []string
	links := 0
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			if len(cur) == 0 {
				return "", nil, errOutside
			}
			cur = cur[:len(cur)-1]
			continue
		}
		if remoteproto.CheckName(name) != nil {
			return "", nil, errOutside
		}
		cand := strings.Join(append(slices.Clone(cur), name), "/")
		fi, err := root.Lstat(cand)
		if err != nil {
			return "", nil, err
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			cur = append(cur, name)
			continue
		}
		if links++; links > maxLinks {
			return "", nil, errOutside
		}
		target, err := root.Readlink(cand)
		if err != nil {
			return "", nil, err
		}
		if target == "" || strings.HasPrefix(target, "/") || strings.ContainsAny(target, `\`+"\x00") {
			return "", nil, errOutside
		}
		queue = append(strings.Split(target, "/"), queue...)
	}
	real := strings.Join(cur, "/")
	if real == "" {
		real = "."
	}
	fi, err := root.Lstat(real)
	if err != nil {
		return "", nil, err
	}
	return real, fi, nil
}

func kindOf(m fs.FileMode) string {
	switch {
	case m.IsDir():
		return remoteproto.KindDir
	case m.IsRegular():
		return remoteproto.KindFile
	}
	return remoteproto.KindOther
}

// maxNames bounds the directory entries read before sorting.
const maxNames = 50000

// List lists a directory: directories and files by name, .git hidden, links
// out of the folder as "outside", devices and the like as "other".
func (f *FS) List(ctx context.Context, folder, path string) (remoteproto.ListResult, error) {
	root, _, err := f.open(folder)
	if err != nil {
		return remoteproto.ListResult{}, err
	}
	defer root.Close()
	real, fi, err := resolve(root, path)
	if err != nil {
		return remoteproto.ListResult{}, fail("list", err)
	}
	if !fi.IsDir() {
		return remoteproto.ListResult{}, refuse("list: not a directory")
	}
	d, err := root.Open(real)
	if err != nil {
		return remoteproto.ListResult{}, fail("list", err)
	}
	defer d.Close()
	var names []string
	truncated := false
	for {
		if ctx.Err() != nil {
			return remoteproto.ListResult{}, ctx.Err()
		}
		batch, err := d.ReadDir(512)
		for _, e := range batch {
			names = append(names, e.Name())
		}
		if len(names) >= maxNames {
			truncated = true
			break
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return remoteproto.ListResult{}, fail("list", err)
		}
	}
	slices.Sort(names)
	res := remoteproto.ListResult{Entries: []remoteproto.Entry{}}
	for _, n := range names {
		if strings.EqualFold(n, ".git") {
			continue
		}
		if remoteproto.CheckEntryName(n) != nil {
			res.Dropped++
			continue
		}
		if len(res.Entries) >= remoteproto.MaxEntries {
			truncated = true
			break
		}
		res.Entries = append(res.Entries, entry(root, remoteproto.Join(path, n), n))
	}
	res.Truncated = truncated
	return res, nil
}

func entry(root *os.Root, rel, name string) remoteproto.Entry {
	e := remoteproto.Entry{Name: name, Kind: remoteproto.KindOther}
	_, fi, err := resolve(root, rel)
	switch {
	case errors.Is(err, errOutside):
		e.Kind = remoteproto.KindOutside
	case err != nil:
	default:
		e.Kind = kindOf(fi.Mode())
		if fi.Mode().IsRegular() {
			e.Size = fi.Size()
		}
	}
	return e
}

// openRegular opens the regular file at path for reading without ever
// blocking, and returns it with its name without links.
func openRegular(root *os.Root, path string) (*os.File, string, fs.FileInfo, error) {
	real, fi, err := resolve(root, path)
	if err != nil {
		return nil, "", nil, err
	}
	if !fi.Mode().IsRegular() {
		if fi.IsDir() {
			return nil, "", nil, refuse("not a file")
		}
		return nil, "", nil, refuse("not a regular file (a device, pipe or socket)")
	}
	file, err := root.OpenFile(real, os.O_RDONLY|syscall.O_NONBLOCK|syscallNoCTTY, 0)
	if err != nil {
		return nil, "", nil, err
	}
	of, err := file.Stat()
	if err != nil || !of.Mode().IsRegular() || !os.SameFile(fi, of) {
		file.Close()
		return nil, "", nil, refuse("the file changed while it was opened")
	}
	return file, real, of, nil
}

// readUpTo reads at most n+1 bytes.
func readUpTo(file *os.File, n int) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(file, int64(n)+1))
	return b, err
}

// version is the SHA-256 version of bytes.
func version(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}

// isBinary: a NUL in the first 8000 bytes, or not UTF-8 (a text cut inside a
// character is cut back to a boundary first).
func isBinary(b []byte, truncated bool) bool {
	if slices.Contains(b[:min(len(b), 8000)], 0) {
		return true
	}
	if truncated {
		for i := 0; i < utf8.UTFMax && len(b) > 0; i++ {
			if r, size := utf8.DecodeLastRune(b); r == utf8.RuneError && size <= 1 {
				b = b[:len(b)-1]
				continue
			}
			break
		}
	}
	return !utf8.Valid(b)
}

// Stat describes the path. A regular file of at most MaxEdit has its version.
func (f *FS) Stat(ctx context.Context, folder, path string) (remoteproto.StatResult, error) {
	root, _, err := f.open(folder)
	if err != nil {
		return remoteproto.StatResult{}, err
	}
	defer root.Close()
	real, fi, err := resolve(root, path)
	if err != nil {
		return remoteproto.StatResult{}, fail("stat", err)
	}
	res := remoteproto.StatResult{Kind: kindOf(fi.Mode()), Size: fi.Size(), MTime: fi.ModTime().Unix()}
	if !fi.Mode().IsRegular() {
		res.Size = 0
		return res, nil
	}
	if fi.Size() <= remoteproto.MaxEdit {
		file, _, _, err := openRegular(root, real)
		if err != nil {
			return remoteproto.StatResult{}, fail("stat", err)
		}
		defer file.Close()
		b, err := readUpTo(file, remoteproto.MaxEdit)
		if err != nil {
			return remoteproto.StatResult{}, fail("stat", err)
		}
		if len(b) <= remoteproto.MaxEdit {
			res.Version, res.Size = version(b), int64(len(b))
		}
	}
	return res, nil
}

// Read returns a regular file's first MaxEdit bytes, base64-encoded. A
// binary or non-UTF-8 file comes without data.
func (f *FS) Read(ctx context.Context, folder, path string) (remoteproto.ReadResult, error) {
	root, _, err := f.open(folder)
	if err != nil {
		return remoteproto.ReadResult{}, err
	}
	defer root.Close()
	if path == "" {
		return remoteproto.ReadResult{}, refuse("read: not a file")
	}
	file, _, fi, err := openRegular(root, path)
	if err != nil {
		return remoteproto.ReadResult{}, fail("read", err)
	}
	defer file.Close()
	b, err := readUpTo(file, remoteproto.MaxEdit)
	if err != nil {
		return remoteproto.ReadResult{}, fail("read", err)
	}
	return readResult(b, fi.Size()), nil
}

// readResult builds the reply for b, the first MaxEdit+1 bytes at most of a
// file of size bytes.
func readResult(b []byte, size int64) remoteproto.ReadResult {
	truncated := len(b) > remoteproto.MaxEdit
	if truncated {
		b = b[:remoteproto.MaxEdit]
		if size < int64(len(b))+1 {
			size = int64(len(b)) + 1
		}
	} else {
		size = int64(len(b))
	}
	res := remoteproto.ReadResult{Size: size, Truncated: truncated, Exists: true}
	if isBinary(b, truncated) {
		res.Binary = true
		return res
	}
	if truncated {
		b = cutRune(b)
	} else {
		res.Version = version(b)
	}
	res.Data = base64.StdEncoding.EncodeToString(b)
	return res
}

// cutRune cuts b back to a character boundary.
func cutRune(b []byte) []byte {
	for i := 0; i < utf8.UTFMax && len(b) > 0; i++ {
		if r, size := utf8.DecodeLastRune(b); r == utf8.RuneError && size <= 1 {
			b = b[:len(b)-1]
			continue
		}
		break
	}
	return b
}

// Write replaces an existing regular file of at most MaxEdit bytes with data,
// when the file's version is expect. The new content goes to a temporary
// file beside it and is renamed over it, so a reader never sees a mix and a
// hard link is replaced, never written through. A symbolic link inside the
// folder writes its target.
//
// The file's directory is opened once, one name at a time without links
// (openDir), and the check, the temporary file and the rename all go through
// that handle by the file's base name: a directory swapped for a link (to
// .git/hooks, say) after the path was resolved cannot redirect the save.
// Saves of one file are serialised across sessions (lockPath), so of two
// saves based on the same version exactly one succeeds.
func (f *FS) Write(ctx context.Context, folder string, p remoteproto.WriteParams) (remoteproto.Version, error) {
	data, err := base64.StdEncoding.DecodeString(p.Data)
	if err != nil || len(data) > remoteproto.MaxEdit {
		return remoteproto.Version{}, &Error{Code: remoteproto.CodeTooLarge, Message: "write: more than a remote workspace can edit"}
	}
	root, top, err := f.open(folder)
	if err != nil {
		return remoteproto.Version{}, err
	}
	defer root.Close()
	if p.Path == "" {
		return remoteproto.Version{}, refuse("write: not a file")
	}
	real, _, err := resolve(root, p.Path)
	if err != nil {
		return remoteproto.Version{}, fail("write", err)
	}
	if real == "." {
		return remoteproto.Version{}, refuse("write: not a file")
	}
	unlock := lockPath(filepath.Join(top, filepath.FromSlash(real)))
	defer unlock()
	testHook("resolved")
	dir, base := pathpkg.Split(real)
	parent, err := openDir(root, strings.TrimSuffix(dir, "/"))
	if err != nil {
		return remoteproto.Version{}, fail("write", err)
	}
	defer parent.Close()
	// The file again, by its base name in the directory now held open: it
	// must still be the regular file the path named, not a link.
	file, now, fi, err := openRegular(parent, base)
	if err != nil {
		return remoteproto.Version{}, fail("write", err)
	}
	if now != base {
		file.Close()
		return remoteproto.Version{}, refuse("write: the file changed while it was opened")
	}
	if fi.Size() > remoteproto.MaxEdit {
		file.Close()
		return remoteproto.Version{}, &Error{Code: remoteproto.CodeTooLarge, Message: "write: the file on the machine is now over the size a remote workspace can edit"}
	}
	if fi.Mode().Perm()&0o200 == 0 || !writable(parent, base, fi) {
		file.Close()
		return remoteproto.Version{}, refuse("write: the file is read-only on the machine")
	}
	cur, err := readUpTo(file, remoteproto.MaxEdit)
	file.Close()
	if err != nil {
		return remoteproto.Version{}, fail("write", err)
	}
	if len(cur) > remoteproto.MaxEdit {
		return remoteproto.Version{}, &Error{Code: remoteproto.CodeTooLarge, Message: "write: the file on the machine is now over the size a remote workspace can edit"}
	}
	if v := version(cur); v != p.Expect {
		return remoteproto.Version{}, &Error{Code: remoteproto.CodeConflict, Message: "the file changed on the machine", Version: &remoteproto.Version{Version: v, Size: int64(len(cur))}}
	}
	if err := ctx.Err(); err != nil {
		return remoteproto.Version{}, err
	}
	testHook("checked")
	tmp, err := tempName(".")
	if err != nil {
		return remoteproto.Version{}, fail("write", err)
	}
	out, err := parent.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
	if err != nil {
		return remoteproto.Version{}, fail("write", err)
	}
	werr := func() error {
		if _, err := out.Write(data); err != nil {
			return err
		}
		if err := out.Chmod(fi.Mode().Perm()); err != nil {
			return err
		}
		return out.Sync()
	}()
	if cerr := out.Close(); werr == nil {
		werr = cerr
	}
	testHook("written")
	if werr == nil {
		werr = parent.Rename(tmp, base)
	}
	if werr != nil {
		_ = parent.Remove(tmp)
		return remoteproto.Version{}, fail("write", werr)
	}
	return remoteproto.Version{Version: version(data), Size: int64(len(data))}, nil
}

// testHookFn, when set by a test, runs at the named points of Write.
var testHookFn func(stage string)

func testHook(stage string) {
	if testHookFn != nil {
		testHookFn(stage)
	}
}

// openDir opens the directory at dir ("" for the folder) inside root as a
// root of its own, one name at a time: each name must be a directory, not a
// link and not .git, and the directory opened must be the one Lstat saw, so
// a name swapped for a link meanwhile is refused instead of followed.
func openDir(root *os.Root, dir string) (*os.Root, error) {
	cur, err := root.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	if dir == "" || dir == "." {
		return cur, nil
	}
	for name := range strings.SplitSeq(dir, "/") {
		next, err := openChildDir(cur, name)
		cur.Close()
		if err != nil {
			return nil, err
		}
		cur = next
	}
	return cur, nil
}

func openChildDir(cur *os.Root, name string) (*os.Root, error) {
	if remoteproto.CheckName(name) != nil {
		return nil, errOutside
	}
	want, err := cur.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !want.IsDir() {
		return nil, errFolderChanged
	}
	next, err := cur.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	got, err := next.Stat(".")
	if err != nil || !os.SameFile(want, got) {
		next.Close()
		return nil, errFolderChanged
	}
	return next, nil
}

// errFolderChanged refuses a save whose directory was swapped meanwhile.
var errFolderChanged = refuse("write: the file's folder changed while it was saved")

// pathLocks serialise the saves of one file (by its absolute resolved path)
// in the whole daemon: every session's FS shares them, so the version check
// and the rename of one save never interleave with another's.
var (
	pathLocksMu sync.Mutex
	pathLocks   = map[string]*pathLock{}
)

type pathLock struct {
	mu   sync.Mutex
	refs int
}

// lockPath locks path and returns the unlock.
func lockPath(path string) func() {
	pathLocksMu.Lock()
	l := pathLocks[path]
	if l == nil {
		l = &pathLock{}
		pathLocks[path] = l
	}
	l.refs++
	pathLocksMu.Unlock()
	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		pathLocksMu.Lock()
		if l.refs--; l.refs == 0 {
			delete(pathLocks, path)
		}
		pathLocksMu.Unlock()
	}
}

// writable reports whether the daemon's user may write the file itself, as a
// local save (which writes in place) would need. The save renames a new file
// over the target, which only needs the directory, so without this check a
// file of another owner would be replaced and change owner.
func writable(root *os.Root, real string, want fs.FileInfo) bool {
	w, err := root.OpenFile(real, os.O_WRONLY|syscall.O_NONBLOCK|syscallNoCTTY, 0)
	if err != nil {
		return false
	}
	defer w.Close()
	got, err := w.Stat()
	return err == nil && got.Mode().IsRegular() && os.SameFile(want, got)
}

func tempName(dir string) (string, error) {
	var r [8]byte
	if _, err := rand.Read(r[:]); err != nil {
		return "", err
	}
	name := ".flint-save-" + hex.EncodeToString(r[:])
	if dir == "." {
		return name, nil
	}
	return dir + "/" + name, nil
}
