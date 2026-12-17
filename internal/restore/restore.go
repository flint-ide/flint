// Package restore keeps each project's UI session (open tabs, terminals, agent
// chats) so a restarted Flint comes back as it was left. The payload is owned
// by the frontend; this package only stores it, one file per project.
package restore

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"flint/internal/config"
)

// MaxSize caps one saved session. The frontend fits the session under it
// (sessionSnapshot.ts, fitSnapshot); this is the hard bound behind that.
const MaxSize = 4 << 20

// ErrTooLarge is returned (wrapped) by Save for a session over MaxSize; the
// saved file is left as it was.
var ErrTooLarge = errors.New("restore: session is too large")

// Store reads and writes session files under dir.
type Store struct {
	dir string
}

// New returns a store that keeps its files in dir (created on first save).
func New(dir string) *Store { return &Store{dir: dir} }

type file struct {
	Root    string          `json:"root"`
	SavedAt time.Time       `json:"savedAt"`
	Data    json.RawMessage `json:"data"`
}

// Load returns the saved session of root, or "" when there is none.
func (s *Store) Load(root string) (string, error) {
	var f file
	if err := config.LoadJSON(s.path(root), &f); err != nil {
		return "", err
	}
	if f.Root != root { // hash collision or a hand-edited file
		return "", nil
	}
	return string(f.Data), nil
}

// Save replaces the saved session of root with data (a JSON document).
// The empty root is the session for files opened without a project.
func (s *Store) Save(root, data string) error {
	if root != "" && !filepath.IsAbs(root) {
		return fmt.Errorf("restore: root %q is not absolute", root)
	}
	if len(data) > MaxSize {
		return fmt.Errorf("%w: %d bytes, limit is %d", ErrTooLarge, len(data), MaxSize)
	}
	if !json.Valid([]byte(data)) {
		return errors.New("restore: session is not valid JSON")
	}
	// Without HTML escaping, data is stored as large as it was measured.
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(file{Root: root, SavedAt: time.Now().UTC(), Data: json.RawMessage(data)}); err != nil {
		return err
	}
	return config.WriteFileAtomic(s.path(root), out.Bytes(), 0o600)
}

// Forget deletes the saved session of root.
func (s *Store) Forget(root string) error {
	err := os.Remove(s.path(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (s *Store) path(root string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(s.dir, hex.EncodeToString(sum[:8])+".json")
}
