package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Bounds on what Readers make the servers do.
const (
	maxReaderFiles   = 40               // files one Reader has open at a time
	maxReaderFile    = 2 << 20          // bytes of a file a Reader opens
	maxReaderLines   = 100              // files whose lines a Reader keeps
	maxReaderServers = 3                // servers running for Readers only
	readerIdle       = 10 * time.Minute // Manager.quietFor
)

// ErrNotRunning: a Reader would have to start a server that runs the
// folder's code, which only opening a file in the editor does.
var ErrNotRunning = errors.New("the language server isn't running")

// Reader asks the language servers of a folder about its files, open in an
// editor or not: for the search of a call path, for agents and for the
// command line. A file no editor has open is opened at the server while it is
// looked at and closed again, so a Reader must be closed. It may start a
// server in a trusted folder, but never one that runs the folder's code (see
// startable); one nobody reads from is stopped after a while. It is safe for
// concurrent use.
type Reader struct {
	m *Manager
	ReaderOptions

	mu     sync.Mutex
	files  map[string]*readerFile
	lines  map[string][]string
	clock  int
	closed bool
}

// ReaderOptions say what a Reader may do.
type ReaderOptions struct {
	// Root is the folder whose servers answer.
	Root string
	// Allowed says why a file may not be read; every path is asked about
	// before it is opened.
	Allowed func(path string) error
	// NoStart is why the Reader may start no server at all, "" when it may.
	NoStart string
}

type readerFile struct {
	users int // requests about it
	last  int // Reader.clock when it was last looked at
}

// NewReader returns a Reader. It starts nothing yet.
func (m *Manager) NewReader(o ReaderOptions) *Reader {
	return &Reader{m: m, ReaderOptions: o, files: map[string]*readerFile{}, lines: map[string][]string{}}
}

// Close closes the files the Reader opened.
func (r *Reader) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	for path := range r.files {
		r.m.giveBack(path)
	}
	r.files = nil
}

// use has path open at its server until done is called.
func (r *Reader) use(path string) (done func(), err error) {
	if err := r.Allowed(path); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, ErrClosed
	}
	f := r.files[path]
	if f == nil {
		r.makeRoom()
		if err := r.m.borrow(key{root: r.Root}, path, r.NoStart); err != nil {
			return nil, err
		}
		f = &readerFile{}
		r.files[path] = f
	}
	r.clock++
	f.users++
	f.last = r.clock
	return func() { r.mu.Lock(); f.users--; r.mu.Unlock() }, nil
}

// makeRoom closes the file that was not looked at for longest.
func (r *Reader) makeRoom() {
	if len(r.files) < maxReaderFiles {
		return
	}
	oldest := ""
	for path, f := range r.files {
		if f.users == 0 && (oldest == "" || f.last < r.files[oldest].last) {
			oldest = path
		}
	}
	if oldest != "" {
		r.m.giveBack(oldest)
		delete(r.files, oldest)
	}
}

// Start waits until path's server answers, starting it if a Reader may.
func (r *Reader) Start(ctx context.Context, path string) error {
	done, err := r.use(path)
	if err != nil {
		return err
	}
	defer done()
	_, err = r.m.serverFor(ctx, path)
	return err
}

// Symbols returns the outline of a file, in document order.
func (r *Reader) Symbols(ctx context.Context, path string) ([]Symbol, error) {
	done, err := r.use(path)
	if err != nil {
		return nil, err
	}
	defer done()
	return r.m.DocumentSymbols(ctx, path)
}

// FindSymbols searches the declarations the folder's running servers know.
func (r *Reader) FindSymbols(ctx context.Context, query string) ([]WorkspaceSymbol, error) {
	return r.m.WorkspaceSymbols(ctx, []string{r.Root}, query)
}

// Definition returns where the symbol at pos is declared.
func (r *Reader) Definition(ctx context.Context, path string, pos Position) ([]Location, error) {
	return r.locations(ctx, path, "textDocument/definition", positionParams(path, pos))
}

// References returns the usages of the symbol at pos, without its declaration.
func (r *Reader) References(ctx context.Context, path string, pos Position) ([]Location, error) {
	params := positionParams(path, pos)
	params["context"] = map[string]any{"includeDeclaration": false}
	return r.locations(ctx, path, "textDocument/references", params)
}

// Implementation returns what implements the symbol at pos.
func (r *Reader) Implementation(ctx context.Context, path string, pos Position) ([]Location, error) {
	return r.locations(ctx, path, "textDocument/implementation", positionParams(path, pos))
}

// locations is without previews: a location may be outside what the Reader
// may read (Line asks).
func (r *Reader) locations(ctx context.Context, path, method string, params map[string]any) ([]Location, error) {
	done, err := r.use(path)
	if err != nil {
		return nil, err
	}
	defer done()
	if method == "textDocument/implementation" {
		srv, err := r.m.serverFor(ctx, path)
		if err != nil {
			return nil, err
		}
		if !srv.can("implementationProvider") {
			return nil, unsupported(srv.language, "find implementations")
		}
	}
	var raw json.RawMessage
	if err := r.m.request(ctx, path, method, params, &raw); err != nil {
		return nil, err
	}
	return decodeLocations(raw), nil
}

// FunctionsAt returns the functions at pos (see Manager.CallHierarchy; it
// leaves the hierarchy open in the editor alone).
func (r *Reader) FunctionsAt(ctx context.Context, path string, pos Position) ([]Function, error) {
	done, err := r.use(path)
	if err != nil {
		return nil, err
	}
	defer done()
	_, fns, err := r.m.functionsAt(ctx, path, pos)
	return fns, err
}

// Calls returns who calls fn or, with outgoing, what it calls; total counts
// the ones the server found.
func (r *Reader) Calls(ctx context.Context, fn Function, outgoing bool) (fns []Function, total int, err error) {
	if !fn.srv.alive() {
		return nil, 0, fmt.Errorf("the %s language server stopped", displayName(fn.srv.language))
	}
	return fn.srv.calls(ctx, fn.raw, outgoing)
}

// Line is a line of a file (zero-based), "" when there is none or the file
// may not be read.
func (r *Reader) Line(path string, n int) string {
	lines := r.Lines(path)
	if n < 0 || n >= len(lines) {
		return ""
	}
	return lines[n]
}

// Lines are the lines of a file, as an editor has it when it is open there.
func (r *Reader) Lines(path string) []string {
	if r.Allowed(path) != nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	lines, ok := r.lines[path]
	if !ok {
		if len(r.lines) >= maxReaderLines {
			clear(r.lines)
		}
		lines = r.m.fileLines(path)
		r.lines[path] = lines
	}
	return lines
}

// CanAnswer says why the Reader gets no answer about path (nil: its server
// runs or can be started). It starts nothing.
func (r *Reader) CanAnswer(path string) error {
	language, _, ok := languageFor(path)
	if !ok {
		return fmt.Errorf("%s has no language server", filepath.Base(path))
	}
	m, k := r.m, key{root: r.Root, language: language}
	refused := m.mayStart(k, r.NoStart)
	m.mu.Lock()
	running := m.runningLocked(k)
	m.mu.Unlock()
	if running {
		return nil
	}
	if refused != nil || m.Place != nil && m.Place(r.Root) != nil {
		return refused // looking for the program in another place takes long
	}
	_, err := m.commandFor(k, nil)
	return err
}

// mayStart says why a Reader may not start k's server. It may in a trusted
// folder, when it is Flint's own choice of a server that needs no trust
// (trust.go). The others run the folder's code: an agent that writes a build
// script or a configuration must not get it run by asking a question.
func (m *Manager) mayStart(k key, noStart string) error {
	if m.Trusted != nil && !m.Trusted(k.root) {
		return ErrRestricted
	}
	spec, builtin := builtinSpec(k.language)
	switch {
	case noStart != "":
	case !builtin || spec.Trust != "" || m.Config != nil && m.Config(k.language).Command != "":
		noStart = "it runs the folder's code"
	default:
		return nil
	}
	return fmt.Errorf("%w for %s. Because %s, only opening a file in Flint's editor starts it: ask the user to open one",
		ErrNotRunning, displayName(k.language), noStart)
}

// runningLocked: k's server runs or starts, or failed, which its error says
// better.
func (m *Manager) runningLocked(k key) bool {
	e := m.servers[k]
	if e == nil {
		return false
	}
	select {
	case <-e.ready:
		return e.srv == nil || e.srv.alive()
	default:
		return true
	}
}

// borrow opens path for a Reader unless it is open already.
func (m *Manager) borrow(k key, path, noStart string) error {
	language, languageID, ok := languageFor(path)
	if !ok {
		return fmt.Errorf("%s has no language server", filepath.Base(path))
	}
	k.language = language
	if m.borrowOpen(path) {
		return nil
	}
	text, err := readSource(path)
	if err != nil {
		return err
	}
	refused := m.mayStart(k, noStart)
	m.mu.Lock()
	defer m.mu.Unlock()
	if doc := m.docs[path]; doc != nil { // meanwhile
		doc.readers++
		return nil
	}
	if !m.runningLocked(k) {
		if refused != nil {
			return refused
		}
		if err := m.roomForServerLocked(); err != nil {
			return err
		}
	}
	doc := &document{key: k, languageID: languageID, version: 1, text: text, readers: 1}
	m.docs[path] = doc
	e := m.ensureServerLocked(k)
	if e.idle != nil {
		e.idle.Stop()
		e.idle = nil
	}
	select {
	case <-e.ready:
		if e.srv != nil {
			m.openDocLocked(e.srv, path, doc)
		}
	default: // start opens it
	}
	return nil
}

func (m *Manager) borrowOpen(path string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	doc := m.docs[path]
	if doc != nil {
		doc.readers++
	}
	return doc != nil
}

// giveBack ends a borrow: the last one closes a file no editor has open.
func (m *Manager) giveBack(path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	doc := m.docs[path]
	if doc == nil || doc.readers == 0 {
		return
	}
	if doc.readers--; doc.readers > 0 || doc.editor {
		return
	}
	m.forgetLocked(path, doc)
	k := doc.key
	e := m.servers[k]
	if e == nil || !e.quiet || m.usedLocked(k, false) {
		return
	}
	select {
	case <-e.ready:
		if e.err != nil { // the next one tries again
			m.dropLocked(k, e)
			return
		}
	default:
	}
	e.idle = time.AfterFunc(m.quietFor, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if !m.closed && m.servers[k] == e && e.quiet && !m.usedLocked(k, false) {
			m.dropLocked(k, e)
		}
	})
}

// roomForServerLocked stops an unused server of the Readers when as many run
// as may.
func (m *Manager) roomForServerLocked() error {
	n := 0
	for k, e := range m.servers {
		if !e.quiet {
			continue
		}
		if n++; n >= maxReaderServers {
			for k, e = range m.servers {
				if e.quiet && !m.usedLocked(k, false) {
					m.dropLocked(k, e)
					return nil
				}
			}
			return errors.New("Flint is answering questions about other folders: try again in a moment")
		}
	}
	return nil
}

// usedLocked reports whether k's server has a document open; with editor,
// one an editor has open.
func (m *Manager) usedLocked(k key, editor bool) bool {
	for _, d := range m.docs {
		if d.key == k && (d.editor || !editor) {
			return true
		}
	}
	return false
}

func (m *Manager) isQuiet(e *entry) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return e.quiet
}

// onlyRead reports whether a file is open for Readers alone at a server that
// reports the problems of open files only: they would show up in Problems
// and vanish again. (gopls reports a folder's closed files too.)
func (m *Manager) onlyRead(language, path string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	doc := m.docs[path]
	return language != "go" && doc != nil && !doc.editor
}

// takeOverLocked: an editor opens a file that a Reader has open, or the first
// one of a server started for a Reader. It hears the problems it missed.
func (m *Manager) takeOverLocked(e *entry, opened string) {
	all := e.quiet
	e.quiet = false
	select {
	case <-e.ready:
	default:
		return
	}
	if e.srv != nil {
		go func() {
			for path, diags := range e.srv.published() {
				if all || path == opened {
					m.diagnostics(path, diags)
				}
			}
		}()
	}
}

// readSource reads a file for didOpen.
func readSource(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > maxReaderFile {
		return "", fmt.Errorf("%s is not a file of at most %d MB", filepath.Base(path), maxReaderFile>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return "", fmt.Errorf("%s is not UTF-8 text", filepath.Base(path))
	}
	return string(data), nil
}
