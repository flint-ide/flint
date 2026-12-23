package chatimage

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/config"
	"flint/internal/osfile"
)

// maxStore bounds the whole folder; past it the oldest pictures go, and a
// chat that still names one says it is no longer kept.
const maxStore = 500 << 20

// Route is where the window reads the pictures (Handler).
const Route = "/chat-image/"

// ErrGone is returned for a picture that is not in the store any more.
var ErrGone = errors.New("the image is no longer kept")

// Store keeps the pictures of every chat below one folder: a folder per
// chat, a file per picture, named by its content.
type Store struct {
	dir string
	max int64

	mu sync.Mutex
}

// New returns a store in dir, created with the first picture.
func New(dir string) *Store { return &Store{dir: dir, max: maxStore} }

// ids are the references Add gives out: the chat's folder and the file.
var ids = regexp.MustCompile(`^[0-9a-f]{16}/[0-9a-f]{32}\.(png|jpg|gif|webp)$`)

// folder is the name of a chat's folder: ids come from the agents, so they
// are never a path.
func folder(chat string) string {
	sum := sha256.Sum256([]byte(chat))
	return hex.EncodeToString(sum[:8])
}

// Add cleans data and keeps it for chat.
func (s *Store) Add(chat string, data []byte) (as.Image, error) {
	clean, info, err := Clean(data)
	if err != nil {
		return as.Image{}, err
	}
	sum := sha256.Sum256(clean)
	id := folder(chat) + "/" + hex.EncodeToString(sum[:16]) + "." + info.Ext
	path := s.path(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if err := os.Chtimes(path, now, now); err != nil {
		if err := config.WriteFileAtomic(path, clean, 0o600); err != nil {
			return as.Image{}, err
		}
		s.prune(path)
	}
	return as.Image{ID: id, Width: info.Width, Height: info.Height}, nil
}

// Read returns the picture id names and its MIME type.
func (s *Store) Read(id string) ([]byte, string, error) {
	if !ids.MatchString(id) {
		return nil, "", ErrGone
	}
	f, err := osfile.OpenRegular(s.path(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", ErrGone
	}
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > MaxBytes {
		return nil, "", ErrTooLarge // not what Add wrote
	}
	return data, mimes[strings.TrimPrefix(filepath.Ext(id), ".")], nil
}

// Copy keeps the picture id names for chat as well and returns its reference
// there: each chat deletes its own when it is closed.
func (s *Store) Copy(id, chat string) (string, error) {
	data, _, err := s.Read(id)
	if err != nil {
		return "", err
	}
	img, err := s.Add(chat, data)
	return img.ID, err
}

// Remove deletes one picture.
func (s *Store) Remove(id string) error {
	if !ids.MatchString(id) {
		return ErrGone
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.path(id)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_ = os.Remove(filepath.Dir(path)) // only when it was the last one
	return nil
}

// Forget deletes every picture of chat.
func (s *Store) Forget(chat string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.RemoveAll(filepath.Join(s.dir, folder(chat)))
}

// Handler serves the pictures to Flint's own window under Route, and
// everything else through next. A picture is an answer of its own that can
// run and load nothing, and no cache keeps it after the chat is closed.
func (s *Store) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := strings.CutPrefix(r.URL.Path, Route)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		data, mime, err := s.Read(id)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", mime)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})
}

func (s *Store) path(id string) string { return filepath.Join(s.dir, filepath.FromSlash(id)) }

// prune deletes the oldest pictures until the folder is within its bound,
// never the one just added.
func (s *Store) prune(added string) {
	type file struct {
		path string
		size int64
		at   time.Time
	}
	var files []file
	var total int64
	_ = filepath.WalkDir(s.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			files = append(files, file{path, info.Size(), info.ModTime()})
			total += info.Size()
		}
		return nil
	})
	if total <= s.max {
		return
	}
	slices.SortFunc(files, func(a, b file) int { return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.path, b.path)) })
	for _, f := range files {
		if total <= s.max {
			return
		}
		if f.path != added && os.Remove(f.path) == nil {
			total -= f.size
			_ = os.Remove(filepath.Dir(f.path)) // only when it was the last one
		}
	}
}
