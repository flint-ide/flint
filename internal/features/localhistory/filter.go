package localhistory

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"flint/internal/depdirs"
	"flint/internal/git"
	"flint/internal/osfile"
	"flint/internal/pathcmp"
	"flint/internal/redact"
	"flint/internal/settings"
)

// filter decides which files are recorded, for one batch: what it learned
// about folders and repositories is kept until the batch is done.
type filter struct {
	roots     []string
	configDir string
	excludes  []string
	maxSize   int64
	skipDirs  map[string]bool
	repos     map[string]*git.Repo // by folder; nil when it is in none
	refused   map[string]bool      // folders whose repository git won't open
}

func newFilter(roots []string, configDir string, s settings.Settings) *filter {
	return &filter{
		roots: roots, configDir: configDir, excludes: s.WatchExclude,
		maxSize:  int64(Section.Get(s).MaxFileKB) << 10,
		skipDirs: map[string]bool{}, repos: map[string]*git.Repo{}, refused: map[string]bool{},
	}
}

// file is a path the filter let through.
type file struct {
	path string // as Flint names it, the key in the store
	real string // with the links of its folder resolved
	repo *git.Repo
	rel  string // to repo.Root
}

// real resolves the links of path's folder, not of its last part: a version
// is of the file at that place. A folder that is gone keeps its name.
func realPath(path string) string {
	dir, rest := filepath.Dir(path), filepath.Base(path)
	for {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(resolved, rest)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return path
		}
		dir, rest = parent, filepath.Join(filepath.Base(dir), rest)
	}
}

// named reports whether path may be recorded as far as its name and folder
// tell, without reading anything but folder markers.
func (f *filter) named(path string) bool {
	if redact.SecretFile(path) {
		return false
	}
	i := slices.IndexFunc(f.roots, func(r string) bool { return pathcmp.Within(r, path) && !pathcmp.Same(r, path) })
	if i < 0 {
		return false
	}
	for dir := filepath.Dir(path); !pathcmp.Same(dir, f.roots[i]) && pathcmp.Within(f.roots[i], dir); dir = filepath.Dir(dir) {
		if f.skipDir(dir) {
			return false
		}
	}
	return true
}

func (f *filter) skipDir(dir string) bool {
	skip, known := f.skipDirs[dir]
	if !known {
		base := filepath.Base(dir)
		skip = base == ".git" || settings.WatchExcluded(f.excludes, base) || depdirs.Is(dir)
		f.skipDirs[dir] = skip
	}
	return skip
}

// admit are those of paths that may be recorded: by name, and not ignored
// by git. A repository git won't answer for is left out as a whole.
func (f *filter) admit(ctx context.Context, paths []string) []file {
	byRepo := map[string][]file{}
	var out []file
	for _, p := range paths {
		if !f.named(p) {
			continue
		}
		real := realPath(p)
		if redact.SecretFile(real) || inConfig(f.configDir, real) {
			continue
		}
		repo, ok := f.repoOf(ctx, filepath.Dir(real))
		if !ok {
			continue
		}
		if repo == nil {
			out = append(out, file{path: p, real: real})
			continue
		}
		if rel, err := repo.Rel(real); err == nil {
			byRepo[repo.Root] = append(byRepo[repo.Root], file{path: p, real: real, repo: repo, rel: rel})
		}
	}
	for _, files := range byRepo {
		rels := make([]string, len(files))
		for i, x := range files {
			rels[i] = x.rel
		}
		ignored, err := files[0].repo.Ignored(ctx, rels)
		if err != nil {
			continue
		}
		for _, x := range files {
			if !ignored[x.rel] {
				out = append(out, x)
			}
		}
	}
	return out
}

// repoOf finds the repository dir is in by the nearest .git above it, so a
// nested checkout answers for its own files. ok is false when there is one
// that git won't open.
func (f *filter) repoOf(ctx context.Context, dir string) (repo *git.Repo, ok bool) {
	if f.refused[dir] {
		return nil, false
	}
	if repo, known := f.repos[dir]; known {
		return repo, true
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		opened, err := git.Open(ctx, dir)
		if err != nil {
			f.refused[dir] = true
			return nil, false
		}
		repo = opened
	} else if parent := filepath.Dir(dir); parent != dir {
		repo, ok = f.repoOf(ctx, parent)
		if !ok {
			f.refused[dir] = true
			return nil, false
		}
	}
	f.repos[dir] = repo
	return repo, true
}

// text is a file's text and modification time.
type text struct {
	data  []byte
	mtime int64
}

// errSkip is read's answer for a file that is not recorded for what it is:
// too large, binary, or not a regular file.
var errSkip = errors.New("not a file local history keeps")

// read reads a file that may be recorded: a regular file (not a link) of at
// most maxSize bytes holding text. A file that is not there is
// fs.ErrNotExist.
func (f *filter) read(path string) (text, error) {
	h, err := osfile.OpenRegular(path)
	if errors.Is(err, osfile.ErrNotRegular) {
		return text{}, errSkip
	}
	if err != nil {
		return text{}, err
	}
	defer h.Close()
	info, err := h.Stat()
	if err != nil {
		return text{}, err
	}
	if info.Size() > f.maxSize {
		return text{}, errSkip
	}
	data, err := io.ReadAll(io.LimitReader(h, f.maxSize+1))
	if err != nil {
		return text{}, err
	}
	if !f.keeps(data) {
		return text{}, errSkip
	}
	return text{data: data, mtime: info.ModTime().UnixNano()}, nil
}

// keeps reports whether data is text within the size limit, by the editor's
// rule for binary files (workspace.ReadFile).
func (f *filter) keeps(data []byte) bool {
	return int64(len(data)) <= f.maxSize && bytes.IndexByte(data[:min(len(data), 8000)], 0) < 0 && utf8.Valid(data)
}

// inConfig reports whether the resolved path real is in Flint's own folder.
func inConfig(configDir, real string) bool {
	return pathcmp.Within(configDir, real) || pathcmp.Within(realPath(configDir), real)
}

func missing(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}
