package rewind

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"flint/internal/config"
	"flint/internal/filehistory"
)

const (
	// maxTurns bounds the steps kept of one chat.
	maxTurns = 100
	// maxRecord bounds a chat's record read into memory.
	maxRecord = 64 << 20
	// sweepAge is how old an unused text must be to go: a younger one may
	// belong to a snapshot whose record is not written yet.
	sweepAge = time.Hour
)

// State is what was at a path at one moment.
type State struct {
	// Hash is the text's SHA-256. The text of a Change.Before is in the
	// store; that of an After need not be.
	Hash string `json:"hash,omitempty"`
	Size int64  `json:"size,omitempty"`
	// ModTime is unix nanoseconds; 0 for a text taken from a commit.
	ModTime int64 `json:"mtime,omitempty"`
	Exec    bool  `json:"exec,omitempty"`
	// Gone: there was no file.
	Gone bool `json:"gone,omitempty"`
	// Skip says why Flint has no copy (a skip constant); the text is not
	// known then.
	Skip string `json:"skip,omitempty"`
}

// The reasons for having no copy of a file.
const (
	skipSecret = "secret" // its name says that it holds credentials
	skipLarge  = "large"
	skipLimit  = "limit" // over the number or size of files one snapshot reads
	skipLink   = "link"  // a symbolic link, a folder, a submodule, a device
	skipFilter = "filter"
	skipRead   = "unreadable"
	// skipIgnored: git ignored the file before the turn, or may have, so it
	// was not looked at.
	skipIgnored = "ignored"
)

// same reports whether two states are the same file; when one was not read,
// by size and time.
func (s State) same(o State) bool {
	switch {
	case s.Gone || o.Gone:
		return s.Gone == o.Gone
	case s.Skip != "" || o.Skip != "":
		return s.ModTime != 0 && s.ModTime == o.ModTime && s.Size == o.Size
	}
	return s.Hash == o.Hash && s.Exec == o.Exec
}

// token names a state for the window: Restore refuses a file whose state is
// not the one the user saw.
func (s State) token() string {
	switch {
	case s.Gone:
		return "gone"
	case s.Skip != "":
		return s.Skip
	case s.Exec:
		return s.Hash + "+x"
	}
	return s.Hash
}

// Change is one file a step changed.
type Change struct {
	// Folder is the index in Step.Folders, Path relative to it with slashes.
	Folder int    `json:"folder"`
	Path   string `json:"path"`
	Before State  `json:"before"`
	After  State  `json:"after"`
	// Why is why the change may not be this agent's (a why constant), "" when
	// it is.
	Why string `json:"why,omitempty"`
}

// Why a change is not taken for the agent's.
const (
	whyYou     = "you"     // Flint wrote the file for the user meanwhile
	whyOther   = "other"   // another chat worked in the folder
	whyUnknown = "unknown" // no edit or command of the agent explains it
	whyRestart = "restart" // Flint did not see the end of the turn
	whyEdited  = "edited"  // changed after the agent, or between its turns
)

// Folder is a folder a step looked at.
type Folder struct {
	Root string `json:"root"`
	// Head and Branch are git's before the step, "" outside a repository.
	Head   string `json:"head,omitempty"`
	Branch string `json:"branch,omitempty"`
}

// The kinds of steps.
const (
	stepTurn = "turn"
	stepBack = "back" // the user went back to an earlier message
	stepUndo = "undo" // and undid that
)

// Point is where a conversation is: Fork's arguments.
type Point struct {
	Session  string `json:"session,omitempty"`
	Position string `json:"position,omitempty"`
}

// Step is what one turn, or one time of going back, changed.
type Step struct {
	// ID is the turn's id (agentsession.Turn), or a random one.
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Time int64  `json:"time"` // unix milliseconds
	// Text is the beginning of the user's message, redacted.
	Text string `json:"text,omitempty"`
	// From is where the conversation was before the message; First: it was
	// empty.
	From  Point `json:"from"`
	First bool  `json:"first,omitempty"`
	// Open: the turn's end was not looked at yet (Record.Before is its start).
	Open    bool     `json:"open,omitempty"`
	Folders []Folder `json:"folders,omitempty"`
	Changes []Change `json:"changes,omitempty"`
	// Partial: more files changed than are listed, or some could not be
	// looked at. Note is why nothing was looked at.
	Partial bool   `json:"partial,omitempty"`
	Note    string `json:"note,omitempty"`
}

// Record is what is kept of one chat.
type Record struct {
	Chat   string `json:"chat"`
	Agent  string `json:"agent"`
	Engine string `json:"engine,omitempty"`
	Cwd    string `json:"cwd"`
	// At is where the conversation is now, as far as Flint saw.
	At    Point  `json:"at"`
	Steps []Step `json:"steps"`
	// Before are the folders at the start of the last turn. Once the turn is
	// settled they spare the next one reading unchanged files again.
	Before []Snapshot `json:"before,omitempty"`
}

func (r *Record) step(id string) int {
	return slices.IndexFunc(r.Steps, func(s Step) bool { return s.ID == id })
}

// open is the turn that is not settled, nil when there is none.
func (r *Record) open() *Step {
	if n := len(r.Steps); n > 0 && r.Steps[n-1].Open {
		return &r.Steps[n-1]
	}
	return nil
}

func (r *Record) add(s Step) {
	r.Steps = append(r.Steps, s)
	if n := len(r.Steps) - maxTurns; n > 0 {
		r.Steps = slices.Delete(r.Steps, 0, n)
	}
}

// store is the folder with the records and the texts.
type store struct {
	dir   string
	blobs *filehistory.Blobs
}

func newStore(dir string) *store {
	return &store{dir: dir, blobs: filehistory.NewBlobs(filepath.Join(dir, "blobs"))}
}

// path names a record by the hash of the chat's id, which an agent chose.
func (s *store) path(chat string) string {
	sum := sha256.Sum256([]byte(chat))
	return filepath.Join(s.dir, "chats", hex.EncodeToString(sum[:16])+".json")
}

// load reads a chat's record; nil when there is none.
func (s *store) load(chat string) (*Record, error) {
	r, err := readRecord(s.path(chat))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return r, err
}

func readRecord(path string) (*Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxRecord))
	if err != nil {
		return nil, err
	}
	var r Record
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, errors.New("what Flint kept of this chat's files is damaged")
	}
	return &r, nil
}

func (s *store) save(r *Record) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	path := s.path(r.Chat)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return config.WriteFileAtomic(path, data, 0o600)
}

// records are the files of all records.
func (s *store) records() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, "chats"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			out = append(out, filepath.Join(s.dir, "chats", e.Name()))
		}
	}
	return out, err
}

func (s *store) clear() error {
	return errors.Join(os.RemoveAll(filepath.Join(s.dir, "chats")), s.blobs.Clear())
}

// Usage is what the copies take on disk.
type Usage struct {
	Chats int   `json:"chats"`
	Bytes int64 `json:"bytes"`
}

func (s *store) usage() (Usage, error) {
	paths, err := s.records()
	if err != nil {
		return Usage{}, err
	}
	u := Usage{Chats: len(paths)}
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil {
			u.Bytes += info.Size()
		}
	}
	sizes, err := s.blobs.Sizes()
	for _, n := range sizes {
		u.Bytes += n
	}
	return u, err
}

type limits struct {
	age   time.Duration
	bytes int64
}

// oldStep is a step prune may drop.
type oldStep struct {
	path, id string
	time     int64
	hashes   []string
}

// prune drops the oldest steps past the limits, then the texts nothing names
// any more. lock is asked for each chat; a chat in use keeps its steps.
func (s *store) prune(ctx context.Context, l limits, now time.Time, lock func(chat string) (unlock func(), ok bool)) error {
	paths, err := s.records()
	if err != nil {
		return err
	}
	sizes, err := s.blobs.Sizes()
	if err != nil {
		return err
	}
	refs := map[string]int{}
	var total int64
	var olds []oldStep
	for _, p := range paths {
		r, err := readRecord(p)
		if err != nil || len(r.Steps) == 0 {
			_ = os.Remove(p) // damaged or empty: nothing can come of it
			continue
		}
		for i, st := range r.Steps {
			o := oldStep{path: p, id: st.ID, time: st.Time, hashes: st.hashes()}
			if i == len(r.Steps)-1 { // the snapshot goes with the last step
				for _, sn := range r.Before {
					o.hashes = append(o.hashes, sn.hashes()...)
				}
			}
			for _, h := range o.hashes {
				if refs[h]++; refs[h] == 1 {
					total += sizes[h]
				}
			}
			olds = append(olds, o)
		}
	}
	slices.SortStableFunc(olds, func(a, b oldStep) int { return cmp.Compare(a.time, b.time) })
	room := l.bytes
	if total > room {
		room -= room / 10 // so the next turn doesn't start this again
	}
	cutoff := now.Add(-l.age).UnixMilli()
	drop := map[string]string{} // the last step to drop of a record
	for _, o := range olds {
		if o.time >= cutoff && total <= room {
			break
		}
		drop[o.path] = o.id
		for _, h := range o.hashes {
			if refs[h]--; refs[h] == 0 {
				total -= sizes[h]
			}
		}
	}

	used := map[string]bool{}
	for _, p := range paths {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r, err := s.dropThrough(p, drop[p], lock)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err // unread, its texts would go below
		}
		for _, st := range r.Steps {
			for _, h := range st.hashes() {
				used[h] = true
			}
		}
		for _, sn := range r.Before {
			for _, h := range sn.hashes() {
				used[h] = true
			}
		}
	}
	return s.blobs.Sweep(used, now.Add(-sweepAge))
}

// dropThrough removes the steps of the record at path up to id ("" none) and
// returns what is left of it.
func (s *store) dropThrough(path, id string, lock func(chat string) (unlock func(), ok bool)) (*Record, error) {
	r, err := readRecord(path)
	if err != nil || id == "" {
		return r, err
	}
	unlock, ok := lock(r.Chat)
	if !ok {
		return r, nil
	}
	defer unlock()
	if r, err = readRecord(path); err != nil { // again: a turn may have ended meanwhile
		return nil, err
	}
	r.Steps = slices.Delete(r.Steps, 0, r.step(id)+1)
	if len(r.Steps) == 0 {
		return &Record{}, os.Remove(path)
	}
	return r, s.save(r)
}

// hashes are the texts the step needs.
func (s Step) hashes() []string {
	var out []string
	for _, c := range s.Changes {
		if c.Before.Hash != "" {
			out = append(out, c.Before.Hash)
		}
	}
	return out
}
