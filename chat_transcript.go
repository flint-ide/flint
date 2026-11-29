package main

import (
	"encoding/json"
	"sync"

	as "flint/internal/agentsession"
	"flint/internal/jsonrpc"
	"flint/internal/seqring"
)

// Chat transcripts of the headless daemon (docs/design/remote-workspaces.md,
// "Remote daemon changes"): a daemon has no window that keeps a chat's events,
// so with --allow-desktop each chat's latest events are kept here, in a ring
// the background host's chats use too, for flint chat show. They start when
// the daemon starts and are never written to disk.

// Bounds of the transcripts.
const (
	transcriptEvents = 2000
	transcriptBytes  = 4 << 20
	transcriptChats  = 64
	// showBudget bounds the events one chat show returns, counted as compact
	// JSON. The command line prints them indented and the remote.cli reply
	// escapes that text again (backslashes and quotes double), so the reply
	// stays under the wire limit (1 MiB) with room to spare even for a
	// transcript heavy in code or escapes.
	showBudget = 128 << 10
)

type transcripts struct {
	mu    sync.Mutex
	chats map[string]*seqring.Ring
	order []string // by the time of the newest event, oldest first
	live  func(id string) bool
}

// newTranscripts keeps at most transcriptChats chats; live says which are
// still open, so a finished chat is dropped before a running one.
func newTranscripts(live func(id string) bool) *transcripts {
	return &transcripts{chats: map[string]*seqring.Ring{}, live: live}
}

// observe adds one chat event.
func (t *transcripts) observe(e as.Event) {
	if t == nil || e.SessionID == "" || e.Seq == 0 {
		return
	}
	data, err := jsonrpc.Marshal(e)
	if err != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.chats[e.SessionID]
	if r == nil {
		r = seqring.New(transcriptBytes, transcriptEvents)
		t.chats[e.SessionID] = r
	}
	r.Add(e.Seq, data)
	for i, id := range t.order {
		if id == e.SessionID {
			t.order = append(t.order[:i], t.order[i+1:]...)
			break
		}
	}
	t.order = append(t.order, e.SessionID)
	for len(t.order) > transcriptChats {
		victim := 0
		for i, id := range t.order {
			if t.live == nil || !t.live(id) {
				victim = i
				break
			}
		}
		delete(t.chats, t.order[victim])
		t.order = append(t.order[:victim], t.order[victim+1:]...)
	}
}

// ids lists the chats that have a transcript.
func (t *transcripts) ids() []string {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.order...)
}

// last is the newest event number of a chat, 0 without a transcript.
func (t *transcripts) last(id string) uint64 {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if r := t.chats[id]; r != nil {
		return r.Last()
	}
	return 0
}

// oldest is the number of the oldest event kept of a chat, 0 without one.
func (t *transcripts) oldest(id string) uint64 {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if r := t.chats[id]; r != nil {
		return r.Oldest()
	}
	return 0
}

// seqs are the newest event numbers of every chat.
func (t *transcripts) seqs() map[string]uint64 {
	out := map[string]uint64{}
	if t == nil {
		return out
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, r := range t.chats {
		out[id] = r.Last()
	}
	return out
}

// after returns the events newer than seq (see seqring.Ring.After).
func (t *transcripts) after(id string, seq uint64) (events []json.RawMessage, reset, more, ok bool) {
	if t == nil {
		return nil, false, false, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.chats[id]
	if r == nil {
		return nil, false, false, false
	}
	items, reset, more := r.After(seq, showBudget)
	for _, it := range items {
		events = append(events, json.RawMessage(it.Data))
	}
	return events, reset, more, true
}
