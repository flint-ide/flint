package rewind

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"flint/internal/filehistory"
	"flint/internal/git"
	"flint/internal/redact"
	"flint/internal/workspace"
)

const (
	// maxEntries bounds the files of one snapshot in a repository: those
	// that differ from the last commit. maxPlainEntries is for a folder
	// without git, where it is every file.
	maxEntries      = 5000
	maxPlainEntries = 20000
	// maxCopies and maxCopied bound the files and bytes one snapshot reads:
	// in a large folder without git the first turns copy the files bit by
	// bit. maxHeld bounds the bytes it has copies of, read again or not.
	maxCopies = 2000
	maxCopied = 64 << 20
	maxHeld   = 256 << 20
	// copyTime is how long the first copies in a folder without git may keep
	// a turn waiting.
	copyTime = 700 * time.Millisecond
	// racy: a file changed this shortly before it was read may have changed
	// again within the same time stamp.
	racy = 2 * time.Second
)

// Why a folder has no snapshot (Step.Note).
var (
	errTooMany = errors.New("the folder has too many changed files to note before a turn")
	errPlain   = errors.New("the folder has too many files to note before a turn, and it is not in a git repository")
)

// Snapshot is a folder at one moment. In a repository Files are the files
// that differ from Head, everything else is as the commit has it; elsewhere
// they are all files.
type Snapshot struct {
	Folder
	Taken int64            `json:"taken"` // unix nanoseconds, when it began
	Files map[string]State `json:"files"`
}

func (s Snapshot) hashes() []string {
	var out []string
	for _, f := range s.Files {
		if f.Hash != "" {
			out = append(out, f.Hash)
		}
	}
	return out
}

// reader reads the files of one folder, never through a symbolic link and
// never outside it.
type reader struct {
	root    *os.Root
	blobs   *filehistory.Blobs // nil: only hash
	maxSize int64
	plain   map[string]bool // folders known to be no links
	copies  int
	copied  int64
	held    int64
	until   time.Time // when to stop reading new files; zero: no limit
	whole   bool      // no limit on copies: the files were chosen one by one
	// last is the text of the last file, nil when it was not read.
	last []byte
}

func openReader(folder string, blobs *filehistory.Blobs, maxSize int64) (*reader, error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	return &reader{root: root, blobs: blobs, maxSize: maxSize, plain: map[string]bool{".": true}}, nil
}

func (r *reader) close() { r.root.Close() }

// errLinked refuses a path that goes through something that is no folder.
var errLinked = errors.New("a folder on the way is a link")

// direct makes sure that every folder above rel is a folder, not a link.
func (r *reader) direct(rel string) error {
	dir := path.Dir(rel)
	if r.plain[dir] {
		return nil
	}
	if err := r.direct(dir); err != nil {
		return err
	}
	info, err := r.root.Lstat(filepath.FromSlash(dir))
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errLinked
	}
	r.plain[dir] = true
	return nil
}

// state is what is at rel now. known is what an earlier snapshot, begun at
// taken, found there: a file with the same size and time is not read again.
func (r *reader) state(rel string, known State, taken int64) State {
	r.last = nil
	if !validRel(rel) {
		return State{Skip: skipLink}
	}
	if err := r.direct(rel); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return State{Gone: true}
		}
		return State{Skip: skipLink}
	}
	name := filepath.FromSlash(rel)
	info, err := r.root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return State{Gone: true}
	}
	if err != nil {
		return State{Skip: skipRead}
	}
	st := State{Size: info.Size(), ModTime: info.ModTime().UnixNano(), Exec: executable(info)}
	skip := func(why string) State { return State{Size: st.Size, ModTime: st.ModTime, Skip: why} }
	bounded := r.blobs != nil && !r.whole
	switch {
	case !info.Mode().IsRegular():
		return skip(skipLink)
	case redact.SecretFile(rel):
		return skip(skipSecret)
	case info.Size() > r.maxSize:
		return skip(skipLarge)
	case bounded && r.held+info.Size() > maxHeld:
		return skip(skipLimit)
	case known.Hash != "" && known.Size == st.Size && known.ModTime == st.ModTime && taken-st.ModTime > int64(racy):
		st.Hash = known.Hash
		r.held += st.Size
		return st
	case bounded && (r.copies >= maxCopies || r.copied+info.Size() > maxCopied || !r.until.IsZero() && time.Now().After(r.until)):
		return skip(skipLimit)
	}
	data, err := r.read(name, info)
	if err != nil {
		return skip(skipRead)
	}
	r.last = data
	r.copies++
	r.copied += int64(len(data))
	r.held += int64(len(data))
	st.Size = int64(len(data))
	if st.Hash, err = r.keep(data); err != nil {
		return skip(skipRead)
	}
	return st
}

func (r *reader) keep(data []byte) (string, error) {
	if r.blobs == nil {
		return filehistory.Hash(data), nil
	}
	return r.blobs.Put(data)
}

// read reads the regular file info describes, and no other that took its
// place.
func (r *reader) read(name string, info fs.FileInfo) ([]byte, error) {
	f, err := r.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	now, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, now) {
		return nil, errLinked
	}
	data, err := io.ReadAll(io.LimitReader(f, r.maxSize+1))
	if err == nil && int64(len(data)) > r.maxSize {
		err = errors.New("the file grew")
	}
	return data, err
}

// validRel refuses names that are not a file of the folder, and git's own
// files.
func validRel(rel string) bool {
	if rel == "" || strings.Contains(rel, `\`) && runtime.GOOS == "windows" || path.Clean(rel) != rel || !filepath.IsLocal(filepath.FromSlash(rel)) {
		return false
	}
	for part := range strings.SplitSeq(rel, "/") {
		if strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}

// hasExec: the file system tells which files can be executed.
const hasExec = runtime.GOOS != "windows"

func executable(info fs.FileInfo) bool { return hasExec && info.Mode()&0o111 != 0 }

// repoOf opens the repository folder is in and says where in it folder is
// ("" at its top); nil without one.
func repoOf(ctx context.Context, folder string) (repo *git.Repo, prefix string, err error) {
	repo, err = git.Open(ctx, folder)
	if errors.Is(err, git.ErrNotRepository) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	rel, err := repo.Rel(folder)
	if err != nil {
		return nil, "", err
	}
	if rel == "." || rel == "" {
		return repo, "", nil
	}
	return repo, rel + "/", nil
}

// dirty lists the files below prefix that differ from the last commit,
// relative to prefix.
func dirty(st git.Status, prefix string) []string {
	paths := make([]string, 0, len(st.Files))
	for _, f := range st.Files {
		paths = append(paths, f.Path)
		if f.OrigPath != "" {
			paths = append(paths, f.OrigPath)
		}
	}
	return below(prefix, paths)
}

// below are those of paths under prefix, relative to it. A nested
// repository, which git names with a slash at the end, is left out.
func below(prefix string, paths []string) []string {
	var out []string
	for _, p := range paths {
		if rel, ok := strings.CutPrefix(p, prefix); ok && validRel(rel) {
			out = append(out, rel)
		}
	}
	return out
}

// takeSnapshot notes the files of folder with their texts. prev is an
// earlier snapshot of it, if there is one.
func takeSnapshot(ctx context.Context, folder string, prev Snapshot, blobs *filehistory.Blobs, maxSize int64) (Snapshot, error) {
	sn := Snapshot{Folder: Folder{Root: folder}, Taken: time.Now().UnixNano(), Files: map[string]State{}}
	repo, prefix, err := repoOf(ctx, folder)
	if err != nil {
		return sn, err
	}
	var files []string
	if repo != nil {
		st, err := repo.Status(ctx)
		if err != nil {
			return sn, err
		}
		sn.Head, sn.Branch = st.Head, st.Branch
		if files = dirty(st, prefix); len(files) > maxEntries {
			return sn, errTooMany
		}
	} else {
		if files, err = workspace.ListFiles(ctx, folder); err != nil {
			return sn, err
		}
		if len(files) > maxPlainEntries {
			return sn, errPlain
		}
		slices.Sort(files) // which files are past the limits does not change from turn to turn
	}
	r, err := openReader(folder, blobs, maxSize)
	if err != nil {
		return sn, err
	}
	defer r.close()
	if repo == nil {
		r.until = time.Now().Add(copyTime)
	}
	for _, rel := range files {
		if ctx.Err() != nil {
			return sn, ctx.Err()
		}
		if validRel(rel) {
			sn.Files[rel] = r.state(rel, prev.Files[rel], prev.Taken)
		}
	}
	return sn, ctx.Err()
}
