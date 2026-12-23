// Package codenav answers questions about a folder's code through its language
// servers: where something is declared and used, who calls it, and which chain
// of calls leads from one function to another. The editor, the tools of
// Flint's agent chats and `flint code` share it
// (docs/design/code-paths.md).
package codenav

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf16"

	"flint/internal/lsp"
	"flint/internal/pathcmp"
)

// maxLine cuts the line of code in an answer (runes).
const maxLine = 160

// Folder is what a Nav may look at.
type Folder struct {
	// Root bounds the questions and the answers: no file outside it is read
	// or named, also not through a link.
	Root string
	// Server is the folder whose language servers answer, Root or one above.
	Server string
	// Base is where relative paths in questions start when a file is there
	// ("": Root).
	Base string
	// Allowed says why a file inside Root may not be read (nil: all may).
	Allowed func(path string) error
	// NoStart is why no server may be started for a question ("": may).
	NoStart string
}

// Nav answers one question, or several about code that doesn't change
// meanwhile: it keeps what the servers said. Close it.
type Nav struct {
	reader *lsp.Reader
	folder Folder
	real   string // Root without links

	mu       sync.Mutex
	outlines map[string]*outline
	places   map[string]place
}

// place is a path inside the folder, or why it is not.
type place struct {
	rel string
	err error
}

// New returns a Nav of the folder. It starts no server yet.
func New(m *lsp.Manager, folder Folder) (*Nav, error) {
	real, err := filepath.EvalSymlinks(folder.Root)
	if err != nil {
		return nil, fmt.Errorf("folder: %w", errors.Unwrap(err))
	}
	n := &Nav{folder: folder, real: real, outlines: map[string]*outline{}, places: map[string]place{}}
	n.reader = m.NewReader(lsp.ReaderOptions{Root: folder.Server, NoStart: folder.NoStart, Allowed: func(path string) error {
		_, err := n.rel(path)
		return err
	}})
	return n, nil
}

// Close gives back the files it opened at the servers.
func (n *Nav) Close() { n.reader.Close() }

// rel is an absolute path relative to the folder, with "/", or why the file
// is none of the folder's.
func (n *Nav) rel(path string) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	p, ok := n.places[path]
	if !ok {
		p.rel, p.err = n.locate(path)
		n.places[path] = p
	}
	return p.rel, p.err
}

func (n *Nav) locate(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("not a file of this folder")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("%s does not exist in the folder", filepath.Base(path))
	}
	inside, ok := pathcmp.Rel(n.real, real)
	if !ok {
		return "", fmt.Errorf("%s is outside the folder", filepath.Base(path))
	}
	if n.folder.Allowed != nil {
		if err := n.folder.Allowed(real); err != nil {
			return "", err
		}
	}
	if rel, ok := pathcmp.Rel(n.folder.Root, path); ok {
		return rel, nil // as the user knows it
	}
	return inside, nil
}

func (n *Nav) inside(path string) bool {
	_, err := n.rel(path)
	return err == nil
}

// file resolves a path of a question, relative to the folder or absolute.
func (n *Nav) file(p string) (string, error) {
	path := filepath.Clean(filepath.FromSlash(p))
	if !filepath.IsAbs(path) {
		based := filepath.Join(n.folder.Base, path)
		if path = filepath.Join(n.folder.Root, path); n.folder.Base != "" && n.inside(based) {
			path = based
		}
	}
	if _, ok := pathcmp.Rel(n.folder.Root, path); !ok {
		return "", fmt.Errorf("%s is outside the folder", p)
	}
	if _, err := n.rel(path); err != nil {
		return "", err
	}
	return path, nil
}

// line is a line of code as answers show it.
func (n *Nav) line(path string, i int) string { return clip(strings.TrimSpace(n.reader.Line(path, i))) }

func clip(s string) string {
	if r := []rune(s); len(r) > maxLine {
		return string(r[:maxLine]) + "…"
	}
	return s
}

// from16 is s after n UTF-16 units, how the protocol counts.
func from16(s string, n int) string {
	for i, r := range s {
		if n <= 0 {
			return s[i:]
		}
		n -= max(1, utf16.RuneLen(r))
	}
	return ""
}
