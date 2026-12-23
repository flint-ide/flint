package agentblame

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"flint/internal/config"
	"flint/internal/osfile"
)

const (
	// maxRepoFile bounds the records of one repository: over it the older
	// half goes.
	maxRepoFile = 8 << 20
	// maxRepos bounds the repositories with records: the ones whose last
	// record is the oldest go.
	maxRepos = 200
)

// Record is a commit Flint saw being made while a command of an agent's chat
// ran.
type Record struct {
	Commit string `json:"commit"`
	// Change names what the commit changes (git.Repo.ChangeIDs), to find it
	// again after a rebase; "" when it has none.
	Change string `json:"change,omitempty"`
	// At is the commit's time, unix seconds.
	At int64 `json:"at,omitempty"`
	// Chat is the chat's session id, Agent its agent's name.
	Chat  string `json:"chat,omitempty"`
	Agent string `json:"agent,omitempty"`
	// Task, Title and Branch are the agent task the chat worked for.
	Task   string `json:"task,omitempty"`
	Title  string `json:"title,omitempty"`
	Branch string `json:"branch,omitempty"`
	// Run, Workflow and Step are the workflow run whose step had the chat.
	Run      string `json:"run,omitempty"`
	Workflow string `json:"workflow,omitempty"`
	Step     string `json:"step,omitempty"`
	// Prompt is the message the chat's turn answered, redacted and cut.
	Prompt string `json:"prompt,omitempty"`
	// User: Flint made the commit for the person at the window. It is
	// nobody else's, whatever another record says.
	User bool `json:"user,omitempty"`
}

// store keeps the records, one append-only file per repository, named by a
// hash of the repository's folder. Several processes may write to it.
type store struct {
	dir string

	mu     sync.Mutex
	cached *repoRecords // of the repository read last
}

// repoRecords are one repository's records.
type repoRecords struct {
	path     string
	size     int64
	modified time.Time

	byCommit map[string]Record
	byChange map[string]Record
	// first is the time of the oldest record's commit.
	first int64
}

func (s *store) path(commonDir string) string {
	if real, err := filepath.EvalSymlinks(commonDir); err == nil {
		commonDir = real
	}
	commonDir = filepath.Clean(commonDir)
	if runtime.GOOS == "windows" {
		commonDir = strings.ToLower(commonDir)
	}
	sum := sha256.Sum256([]byte(commonDir))
	return filepath.Join(s.dir, hex.EncodeToString(sum[:16])+".jsonl")
}

// add appends records of the repository.
func (s *store) add(commonDir string, records ...Record) error {
	if len(records) == 0 {
		return nil
	}
	var lines bytes.Buffer
	for _, r := range records {
		line, err := json.Marshal(r)
		if err != nil {
			return err
		}
		lines.Write(line)
		lines.WriteByte('\n')
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	unlock, err := osfile.Lock(filepath.Join(s.dir, "lock"))
	if err != nil {
		return err
	}
	defer unlock()
	path := s.path(commonDir)
	size, created, err := appendLines(path, lines.Bytes())
	if err != nil {
		return err
	}
	if size > maxRepoFile {
		if err := dropOlderHalf(path); err != nil {
			return err
		}
	}
	if created {
		return s.dropOldRepos()
	}
	return nil
}

// appendLines adds whole lines in one write and says how large the file is
// now. A line a crash cut off is ended first, so it spoils only itself.
func appendLines(path string, lines []byte) (size int64, created bool, err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return 0, false, err
	}
	info, err := f.Stat()
	if err == nil && info.Size() > 0 {
		last := make([]byte, 1)
		if _, err = f.ReadAt(last, info.Size()-1); err == nil && last[0] != '\n' {
			lines = append([]byte{'\n'}, lines...)
		}
	}
	if err == nil {
		_, err = f.Write(lines)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return 0, false, err
	}
	return info.Size() + int64(len(lines)), info.Size() == 0, nil
}

func dropOlderHalf(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	data = data[len(data)/2:]
	_, data, _ = bytes.Cut(data, []byte{'\n'})
	return config.WriteFileAtomic(path, data, 0o600)
}

func (s *store) dropOldRepos() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	type file struct {
		path string
		at   time.Time
	}
	var files []file
	for _, e := range entries {
		if info, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), ".jsonl") {
			files = append(files, file{filepath.Join(s.dir, e.Name()), info.ModTime()})
		}
	}
	slices.SortFunc(files, func(a, b file) int { return b.at.Compare(a.at) })
	for _, f := range files[min(len(files), maxRepos):] {
		if err := os.Remove(f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// read gives the repository's records; the result must not be changed.
func (s *store) read(commonDir string) (*repoRecords, error) {
	path := s.path(commonDir)
	f, err := osfile.OpenRegular(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &repoRecords{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.cached; c != nil && c.path == path && c.size == info.Size() && c.modified.Equal(info.ModTime()) {
		return c, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, 2*maxRepoFile))
	if err != nil {
		return nil, err
	}
	all := &repoRecords{path: path, size: info.Size(), modified: info.ModTime(), byCommit: map[string]Record{}, byChange: map[string]Record{}}
	users := map[string]bool{}
	var records []Record
	for line := range bytes.Lines(data) {
		var r Record
		if json.Unmarshal(line, &r) != nil || r.Commit == "" {
			continue // cut off by a crash
		}
		if r.User {
			users[r.Commit] = true
		} else {
			records = append(records, r)
		}
	}
	for _, r := range records {
		if users[r.Commit] {
			continue
		}
		if _, ok := all.byCommit[r.Commit]; !ok {
			all.byCommit[r.Commit] = r
		}
		// The same change made twice is the first one's.
		if _, ok := all.byChange[r.Change]; !ok && r.Change != "" {
			all.byChange[r.Change] = r
		}
		if all.first == 0 || r.At < all.first {
			all.first = r.At
		}
	}
	s.cached = all
	return all, nil
}

// clear deletes every record.
func (s *store) clear() error {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	unlock, err := osfile.Lock(filepath.Join(s.dir, "lock"))
	if err != nil {
		return err
	}
	defer unlock()
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".jsonl") {
			if rmErr := os.Remove(filepath.Join(s.dir, e.Name())); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
				err = errors.Join(err, rmErr)
			}
		}
	}
	return err
}
