package remotecode

import (
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"flint/internal/pathcmp"
	"flint/internal/remoteproto"
)

// URIPath is the absolute path of a file: URI, as a server or adapter wrote
// it. Any other scheme (jdt:, untitled:, http:), a host other than the local
// one, a relative path or a path with a NUL is refused.
func URIPath(uri string) (string, bool) {
	if len(uri) > remoteproto.MaxPath*3 || strings.ContainsRune(uri, 0) {
		return "", false
	}
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") {
		return "", false
	}
	p := filepath.FromSlash(u.Path)
	if strings.ContainsRune(p, 0) || !filepath.IsAbs(p) {
		return "", false
	}
	return p, true
}

// Rel is the one way a path from a language server or a debug adapter
// reaches the wire: abs (absolute, from a file: URI or a DAP source) as a
// path relative to folder, with slashes, or false. It refuses a path outside
// the folder or the folder itself, one that resolves through a symbolic link
// to outside (or into .git), and one remoteproto.CheckPath does not accept
// (.git anywhere, control and bidi characters, Windows forms, over-long
// paths). A path that does not exist cannot be resolved and is refused.
func Rel(folder, abs string) (string, bool) {
	if abs == "" || strings.ContainsRune(abs, 0) || !filepath.IsAbs(abs) || folder == "" {
		return "", false
	}
	abs = filepath.Clean(abs)
	rel, ok := inside(folder, abs)
	if !ok {
		return "", false
	}
	rf, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return "", false
	}
	ra, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", false
	}
	rrel, ok := inside(rf, ra)
	if !ok || remoteproto.CheckPath(rrel) != nil {
		return "", false
	}
	if remoteproto.CheckPath(rel) != nil {
		return "", false
	}
	return rel, true
}

// inside is p relative to root with slashes, false when p is root itself or
// outside it.
func inside(root, p string) (string, bool) {
	rel, ok := pathcmp.Rel(root, p)
	if !ok || rel == "." || rel == "" {
		return "", false
	}
	return rel, true
}

// RelURI is Rel of a file: URI.
func RelURI(folder, uri string) (string, bool) {
	p, ok := URIPath(uri)
	if !ok {
		return "", false
	}
	return Rel(folder, p)
}

// Abs joins a path relative to folder (checked with remoteproto.CheckPath)
// to it, for a server or an adapter. The path need not exist, but what of it
// exists is resolved like Rel does: a path that goes through a symbolic link
// to outside the folder (or into .git), or through a dangling link, is
// refused. The result is the joined path, not the resolved one.
func Abs(folder, rel string) (string, error) {
	if rel == "" {
		return "", errors.New("a document needs a path")
	}
	if err := remoteproto.CheckPath(rel); err != nil {
		return "", err
	}
	if !filepath.IsAbs(folder) {
		return "", errors.New("the folder is not absolute")
	}
	abs := filepath.Join(folder, filepath.FromSlash(rel))
	rf, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return "", errors.New("the folder cannot be resolved")
	}
	ra, err := resolveExisting(abs)
	if err != nil {
		return "", err
	}
	rrel, ok := inside(rf, ra)
	if !ok || remoteproto.CheckPath(rrel) != nil {
		return "", errors.New("the path leaves the folder")
	}
	return abs, nil
}

// resolveExisting resolves the symbolic links of the longest existing prefix
// of abs and appends the rest as it is.
func resolveExisting(abs string) (string, error) {
	var tail []string
	p := abs
	for {
		r, err := filepath.EvalSymlinks(p)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				r = filepath.Join(r, tail[i])
			}
			return r, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", errors.New("the path cannot be resolved")
		}
		if fi, lerr := os.Lstat(p); lerr == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return "", errors.New("the path goes through a dangling link")
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", errors.New("the path cannot be resolved")
		}
		tail = append(tail, filepath.Base(p))
		p = parent
	}
}
