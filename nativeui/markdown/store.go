package markdown

import "sync"

// Mode is how a Markdown file is shown: source only, side by side, or the
// rendering only (store/preview.ts MarkdownMode).
type Mode string

// The modes.
const (
	ModeEditor  Mode = "editor"
	ModeSplit   Mode = "split"
	ModePreview Mode = "preview"
)

// Store is store/preview.ts: the preview mode of each Markdown file and the
// SVG files shown as source text instead of the image. It is safe for
// concurrent use; Subscribe replaces the web store's subscription.
type Store struct {
	mu        sync.Mutex
	markdown  map[string]Mode
	svgSource map[string]bool
	subs      map[int]func()
	next      int
}

// NewStore returns an empty store: every file in plain editor mode.
func NewStore() *Store {
	return &Store{markdown: map[string]Mode{}, svgSource: map[string]bool{}, subs: map[int]func(){}}
}

// Mode returns the mode of a Markdown file (ModeEditor unless set).
func (s *Store) Mode(path string) Mode {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.markdown[path]; ok {
		return m
	}
	return ModeEditor
}

// SetMode sets a Markdown file's mode; ModeEditor forgets the entry.
func (s *Store) SetMode(path string, m Mode) {
	s.mu.Lock()
	if m == ModeEditor || m == "" {
		delete(s.markdown, path)
	} else {
		s.markdown[path] = m
	}
	s.mu.Unlock()
	s.notify()
}

// SVGSource reports whether an SVG file is shown as source text.
func (s *Store) SVGSource(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.svgSource[path]
}

// ToggleSVGSource flips between an SVG's image and its source text.
func (s *Store) ToggleSVGSource(path string) {
	s.mu.Lock()
	if s.svgSource[path] {
		delete(s.svgSource, path)
	} else {
		s.svgSource[path] = true
	}
	s.mu.Unlock()
	s.notify()
}

// Subscribe calls fn after every change (outside the store's lock, possibly
// from any goroutine) until the returned function is called.
func (s *Store) Subscribe(fn func()) (unsubscribe func()) {
	s.mu.Lock()
	id := s.next
	s.next++
	s.subs[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.subs, id)
		s.mu.Unlock()
	}
}

func (s *Store) notify() {
	s.mu.Lock()
	fns := make([]func(), 0, len(s.subs))
	for _, f := range s.subs {
		fns = append(fns, f)
	}
	s.mu.Unlock()
	for _, f := range fns {
		f()
	}
}
