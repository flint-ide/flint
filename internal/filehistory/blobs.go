package filehistory

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// maxText bounds what a read unpacks, above any allowed file size.
const maxText = 16 << 20

// Blobs is a folder of texts, each stored once under its hash, compressed.
// It has no lock of its own: its owner holds one while it writes or removes.
type Blobs struct {
	dir string
	// added counts the bytes stored since the owner's last cleanup.
	added atomic.Int64
}

// NewBlobs returns the texts in dir, which is created when one is stored.
func NewBlobs(dir string) *Blobs { return &Blobs{dir: dir} }

func (b *Blobs) path(hash string) string { return filepath.Join(b.dir, hash[:2], hash) }

// Hash is the hash a text is stored under.
func Hash(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}

func validHash(h string) bool {
	if len(h) != 2*sha256.Size {
		return false
	}
	return strings.Trim(h, "0123456789abcdef") == ""
}

// Put stores text unless it is there, and returns its hash.
func (b *Blobs) Put(text []byte) (hash string, err error) {
	hash = Hash(text)
	return hash, b.write(hash, text)
}

// write stores text under hash. The rename makes it appear whole; there is no
// fsync, because a text cut off by a power loss is found by its hash when it
// is read, and written again here only if empty.
func (b *Blobs) write(hash string, text []byte) error {
	path := b.path(hash)
	if info, err := os.Lstat(path); err == nil && info.Size() > 0 {
		now := time.Now()
		_ = os.Chtimes(path, now, now) // Sweep: it is used again
		return nil
	}
	var buf bytes.Buffer
	z, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed) // the level is valid
	if _, err := z.Write(text); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "tmp-*") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(buf.Bytes())
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	b.added.Add(max(int64(buf.Len()), block))
	return nil
}

// Added is how many bytes were stored since ResetAdded.
func (b *Blobs) Added() int64 { return b.added.Load() }

// ResetAdded starts counting again, after a cleanup.
func (b *Blobs) ResetAdded() { b.added.Store(0) }

// Get is the text stored under hash, checked against it.
func (b *Blobs) Get(hash string) ([]byte, error) {
	if !validHash(hash) {
		return nil, ErrNoVersion
	}
	f, err := os.Open(b.path(hash))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrDamaged
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, ErrDamaged
	}
	text, err := io.ReadAll(io.LimitReader(z, maxText))
	if err != nil || Hash(text) != hash {
		return nil, ErrDamaged
	}
	return text, nil
}

// Remove deletes the text stored under hash, if there is one.
func (b *Blobs) Remove(hash string) error {
	if !validHash(hash) {
		return ErrNoVersion
	}
	if err := os.Remove(b.path(hash)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Sweep deletes the texts not in used that were last stored before the time
// given: younger ones may belong to a list that is still being written.
func (b *Blobs) Sweep(used map[string]bool, before time.Time) error {
	sizes, err := b.Sizes()
	if err != nil {
		return err
	}
	for hash := range sizes {
		if used[hash] {
			continue
		}
		if info, err := os.Lstat(b.path(hash)); err != nil || !info.ModTime().Before(before) {
			continue
		}
		if err := b.Remove(hash); err != nil {
			return err
		}
	}
	b.ResetAdded()
	return nil
}

// Clear deletes every text.
func (b *Blobs) Clear() error {
	b.ResetAdded()
	return os.RemoveAll(b.dir)
}

// Sizes are the stored texts by their hash and what they take on disk; it deletes the
// temporary files a crash left behind.
func (b *Blobs) Sizes() (map[string]int64, error) {
	out := map[string]int64{}
	err := filepath.WalkDir(b.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.HasPrefix(d.Name(), "tmp-") {
			return os.Remove(p)
		}
		if !validHash(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out[d.Name()] = max(info.Size(), block)
		return nil
	})
	return out, err
}
