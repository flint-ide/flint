package rewind

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"flint/internal/agentsession"
	"flint/internal/feature"
	"flint/internal/git"
)

const (
	// previewTime bounds the git calls of a preview.
	previewTime = 30 * time.Second
	// maxDiffText bounds a text sent to the window for a diff.
	maxDiffText = 1 << 20

	// eventDone tells the window which files going back wrote.
	eventDone = "rewind:done"
)

// API goes back in agent chats for the window.
type API struct {
	t *tracker
}

// The kinds of Preview.Conversation: what a chat at the earlier message is.
const (
	// ConversationExact: a copy of the conversation as it was before the
	// message; the agent knows nothing that came after.
	ConversationExact = "exact"
	// ConversationNew: the message was the first, so it is a new chat.
	ConversationNew = "new"
	// ConversationText: a new chat whose draft quotes the earlier messages.
	ConversationText = "text"
)

// The values of File.Change: what going back does to the file.
const (
	changeText   = "modify"
	changeCreate = "create"
	changeDelete = "delete"
	changeMode   = "mode"
)

// File is a file going back would change.
type File struct {
	Path   string `json:"path"` // absolute
	Name   string `json:"name"` // in its folder, with slashes
	Change string `json:"change"`
	// Now is the state it is in, which Restore compares (Pick.Now).
	Now string `json:"now"`
	// Why says why it is left alone unless the user picks it: you, other,
	// unknown, restart or edited; "" when only the agent changed it.
	Why string `json:"why"`
}

// KeptFile is a file that changed and that Flint cannot bring back.
type KeptFile struct {
	Path string `json:"path"`
	Name string `json:"name"`
	// Reason is secret, large, limit, link, filter, unreadable or ignored.
	Reason string `json:"reason"`
}

// Preview is what going back to before a message means.
type Preview struct {
	Turn string `json:"turn"`
	// Text is the beginning of the message, Time when it was sent.
	Text  string     `json:"text"`
	Time  int64      `json:"time"`
	Agent string     `json:"agent"`
	Files []File     `json:"files"`
	Kept  []KeptFile `json:"kept"`
	// Partial: some changes are not listed. Note is why there is nothing
	// about the files at all.
	Partial bool   `json:"partial"`
	Note    string `json:"note"`
	// Commits were made since, in the folders' repositories; Moved: a
	// folder's branch is another one, or its history was rewritten.
	Commits int  `json:"commits"`
	Moved   bool `json:"moved"`
	// Conversation is exact, new or text.
	Conversation string `json:"conversation"`
}

// errNoTurn is the answer for a message Flint has nothing about.
var errNoTurn = errors.New("Flint noted nothing for this message: it was sent before Flint kept the files of a turn, or that is too long ago")

// chat locks a chat's record and reads it, with the turn that just ended
// settled. It refuses a chat that is working.
func (a *API) chat(id string) (rec *Record, unlock func(), err error) {
	info, _ := a.t.host.Chat(id)
	if info.Busy {
		return nil, nil, errBusy
	}
	unlock = a.t.lock(id)
	// Again: a turn that starts now waits for the lock.
	if now, _ := a.t.host.Chat(id); now.Busy {
		unlock()
		return nil, nil, errBusy
	}
	rec, err = a.t.record(id, info.Continues)
	if err == nil && rec == nil {
		err = errNoTurn
	}
	if err != nil {
		unlock()
		return nil, nil, err
	}
	if rec.open() != nil {
		a.t.settle(rec)
		err = a.t.store.save(rec)
	}
	if err != nil {
		unlock()
		return nil, nil, err
	}
	return rec, unlock, nil
}

var errBusy = errors.New("the agent is working: stop it or wait until it is done")

// from is the index of a turn's step.
func (rec *Record) from(turn string) (int, error) {
	i := rec.step(turn)
	if i < 0 || rec.Steps[i].Kind != stepTurn {
		return 0, errNoTurn
	}
	return i, nil
}

// Preview says what going back to before the message of a turn would change.
func (a *API) Preview(ctx context.Context, chat, turn string) (Preview, error) {
	rec, unlock, err := a.chat(chat)
	if err != nil {
		return Preview{}, err
	}
	defer unlock()
	i, err := rec.from(turn)
	if err != nil {
		return Preview{}, err
	}
	step := rec.Steps[i]
	p := Preview{Turn: turn, Text: step.Text, Time: step.Time, Agent: rec.Agent, Files: []File{}, Kept: []KeptFile{}, Conversation: ConversationText}
	switch {
	case step.First:
		p.Conversation = ConversationNew
	case step.From.Position != "": // only an agent that can fork says where it is
		p.Conversation = ConversationExact
	}
	for _, s := range rec.Steps[i:] {
		p.Partial = p.Partial || s.Partial || s.Note != ""
	}
	if step.Note != "" {
		p.Note, p.Partial = step.Note, false
		return p, nil
	}
	items, err := a.look(rec.Steps[i:])
	if err != nil {
		return Preview{}, err
	}
	for _, it := range items {
		switch {
		case it.kept != "":
			p.Kept = append(p.Kept, KeptFile{Path: it.abs(), Name: it.path, Reason: it.kept})
		case it.change != "":
			p.Files = append(p.Files, File{Path: it.abs(), Name: it.path, Change: it.change, Now: it.now, Why: it.why})
		}
	}
	ctx, cancel := context.WithTimeout(ctx, previewTime)
	defer cancel()
	for _, f := range step.Folders {
		n, moved := since(ctx, f)
		p.Commits += n
		p.Moved = p.Moved || moved
	}
	return p, nil
}

// since counts the commits made in f's repository since the step, and says
// whether its branch is not the one it was, or was rewritten.
func since(ctx context.Context, f Folder) (commits int, moved bool) {
	if f.Head == "" {
		return 0, false
	}
	repo, err := git.Open(ctx, f.Root)
	if err != nil {
		return 0, true
	}
	branch, head := repo.Head(ctx)
	if head == f.Head {
		return 0, branch != f.Branch
	}
	if head == "" || !repo.IsAncestor(ctx, f.Head, head) {
		return 0, true
	}
	commits, err = repo.CountBetween(ctx, f.Head, head)
	return commits, err != nil || branch != f.Branch
}

// item is a planned file as it is now.
type item struct {
	job
	state State
	// kept is why it can't be brought back, change what going back does; both
	// empty when the file already is what it was.
	kept, change string
}

// look compares what taking steps back would make with the files as they are.
func (a *API) look(steps []Step) ([]item, error) {
	var out []item
	var r *reader
	defer func() {
		if r != nil {
			r.close()
		}
	}()
	for _, p := range plan(steps) {
		if r == nil || r.root.Name() != p.folder {
			if r != nil {
				r.close()
			}
			var err error
			if r, err = openReader(p.folder, nil, a.t.maxSize()); err != nil {
				return nil, fmt.Errorf("the chat's folder can't be read: %w", err)
			}
		}
		it := item{job: job{planned: p}, state: r.state(p.path, State{}, 0)}
		it.now = it.state.token()
		if it.why == "" && !it.state.same(it.expect) {
			it.why = whyEdited
		}
		switch {
		case p.target.Skip != "":
			// The same file again, or one Flint knows nothing about.
			if !p.target.same(it.state) {
				it.kept = p.target.Skip
			}
		case it.state.Skip != "":
			it.kept = it.state.Skip
		case p.target.same(it.state):
		case p.target.Gone:
			it.change = changeDelete
		case it.state.Gone:
			it.change = changeCreate
		case p.target.Hash == it.state.Hash:
			it.change = changeMode
		default:
			it.change = changeText
		}
		out = append(out, it)
	}
	return out, nil
}

// Diff is one file of a preview: its text now and what going back makes of
// it.
type Diff struct {
	Now    string `json:"now"`
	Then   string `json:"then"`
	Binary bool   `json:"binary"`
	Large  bool   `json:"large"`
}

// Diff reads one file of a preview.
func (a *API) Diff(chat, turn, path string) (Diff, error) {
	rec, unlock, err := a.chat(chat)
	if err != nil {
		return Diff{}, err
	}
	defer unlock()
	i, err := rec.from(turn)
	if err != nil {
		return Diff{}, err
	}
	for _, p := range plan(rec.Steps[i:]) {
		if (job{planned: p}).abs() != path {
			continue
		}
		var then, now []byte
		if p.target.Skip != "" {
			return Diff{}, errors.New("Flint has no copy of this file")
		}
		if !p.target.Gone {
			if then, err = a.t.store.blobs.Get(p.target.Hash); err != nil {
				return Diff{}, err
			}
		}
		r, err := openReader(p.folder, nil, a.t.maxSize())
		if err != nil {
			return Diff{}, err
		}
		defer r.close()
		if st := r.state(p.path, State{}, 0); st.Skip != "" {
			return Diff{}, errors.New("the file can't be read now")
		}
		now = r.last
		switch {
		case binary(then) || binary(now):
			return Diff{Binary: true}, nil
		case len(then) > maxDiffText || len(now) > maxDiffText:
			return Diff{Large: true}, nil
		}
		return Diff{Now: string(now), Then: string(then)}, nil
	}
	return Diff{}, errors.New("this file is not one the turn changed")
}

func binary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 || !utf8.Valid(data)
}

// Restore makes the picked files what they were before the message of a
// turn. A file that is not in the state the preview showed is left alone.
func (a *API) Restore(ctx context.Context, chat, turn string, picks []Pick) (Result, error) {
	rec, unlock, err := a.chat(chat)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	i, err := rec.from(turn)
	if err != nil {
		return Result{}, err
	}
	return a.restore(ctx, rec, stepBack, rec.Steps[i:], picks)
}

// Undo takes back what Restore or an earlier Undo did, in the files nobody
// changed since.
func (a *API) Undo(ctx context.Context, chat, step string) (Result, error) {
	rec, unlock, err := a.chat(chat)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	i := rec.step(step)
	if i < 0 || rec.Steps[i].Kind == stepTurn {
		return Result{}, errors.New("there is nothing to undo")
	}
	var picks []Pick
	var left []LeftFile
	items, err := a.look(rec.Steps[i : i+1])
	if err != nil {
		return Result{}, err
	}
	for _, it := range items {
		switch {
		case it.why != "" || it.kept != "":
			left = append(left, LeftFile{Path: it.abs(), Reason: "it changed since"})
		case it.change != "":
			picks = append(picks, Pick{Path: it.abs(), Now: it.now})
		}
	}
	res, err := a.restore(ctx, rec, stepUndo, rec.Steps[i:i+1], picks)
	res.Left = append(left, res.Left...)
	if res.Left == nil {
		res.Left = []LeftFile{}
	}
	return res, err
}

func (a *API) restore(ctx context.Context, rec *Record, kind string, steps []Step, picks []Pick) (Result, error) {
	byPath := map[string]planned{}
	for _, p := range plan(steps) {
		byPath[job{planned: p}.abs()] = p
	}
	jobs := make([]job, 0, len(picks))
	for _, pick := range picks {
		p, ok := byPath[pick.Path]
		if !ok || p.target.Skip != "" {
			return Result{}, fmt.Errorf("%s is not a file that can be brought back", pick.Path)
		}
		if !slices.ContainsFunc(jobs, func(j job) bool { return j.planned == p }) {
			jobs = append(jobs, job{planned: p, now: pick.Now})
		}
	}
	res, err := a.t.apply(ctx, rec, kind, jobs)
	if len(res.Restored) > 0 {
		a.t.host.Emit(eventDone, res.Restored)
	}
	return res, err
}

// Fork opens the conversation as it was before the message of a turn as a
// chat of its own (Preview.Conversation exact). Nothing is sent, and the chat
// it comes from stays as it is.
func (a *API) Fork(ctx context.Context, chat, turn string) (agentsession.SessionInfo, error) {
	rec, unlock, err := a.chat(chat)
	if err != nil {
		return agentsession.SessionInfo{}, err
	}
	defer unlock()
	i, err := rec.from(turn)
	if err != nil {
		return agentsession.SessionInfo{}, err
	}
	at := rec.Steps[i].From
	if at.Position == "" {
		return agentsession.SessionInfo{}, agentsession.ErrNoFork
	}
	info, err := a.t.host.ForkChat(ctx, feature.ChatFork{
		Chat: chat, Agent: rec.Agent, Engine: rec.Engine, Cwd: rec.Cwd, Session: at.Session, Position: at.Position,
	})
	if err != nil {
		return info, err
	}
	// The copy's messages can be gone back to as well: it gets the record,
	// with everything that happened to the files since.
	mine := *rec
	mine.Chat, mine.At = info.ID, at
	return info, a.t.store.save(&mine)
}

// Usage is what the kept files take on disk.
func (a *API) Usage() (Usage, error) { return a.t.store.usage() }

// Clear forgets the files of every chat's earlier turns.
func (a *API) Clear() error { return a.t.store.clear() }
