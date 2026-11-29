package remote

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"flint/internal/jsonrpc"
	"flint/internal/remoteproto"
)

// ErrNoFiles: the daemon does not list the stage (b) methods in hello, so it
// serves no files (an older Flint on the machine).
var ErrNoFiles = errors.New("Flint on the machine is too old to show its files")

// HasFiles reports a connected link whose daemon serves every stage (b)
// method.
func (l *DaemonLink) HasFiles() bool {
	h, ok := l.Hello()
	return ok && h.HasFiles()
}

// conn is the connected link's connection, or why there is none.
func (l *DaemonLink) conn() (*daemonConn, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.closed:
		return nil, ErrClosed
	case l.cur == nil:
		return nil, l.notConnectedLocked()
	case !l.hello.HasFiles():
		return nil, ErrNoFiles
	}
	return l.cur, nil
}

// Request runs one stage (b) method and decodes its reply into result. It is
// never interactive: it takes a read slot, waits at most the method's limit
// (remoteproto.ReadWait, CommitWait) and cannot be the subject of a
// ui.confirm. A refusal of the daemon is a *remoteproto.Refusal; a link that
// is down is ErrNotConnected. The caller checks the reply.
func (l *DaemonLink) Request(ctx context.Context, method string, params, result any) error {
	if !slices.Contains(remoteproto.Methods, method) || method == remoteproto.MethodSearch {
		return fmt.Errorf("not a request of the remote protocol: %s", method)
	}
	dc, err := l.conn()
	if err != nil {
		return err
	}
	release, err := l.acquire(ctx, dc, false)
	if err != nil {
		return err
	}
	defer release()
	wait := remoteproto.ReadWait
	if method == remoteproto.MethodGitCommit {
		wait = remoteproto.CommitWait
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	return mapCallError(dc, dc.rpc.Call(ctx, method, params, result))
}

// mapCallError turns an error of a call into what callers act on.
func mapCallError(dc *daemonConn, err error) error {
	if err == nil {
		return nil
	}
	var rpcErr *jsonrpc.Error
	if errors.As(err, &rpcErr) {
		r := &remoteproto.Refusal{Code: rpcErr.Code, Message: remoteproto.Cut(remoteproto.CleanText(rpcErr.Message), 500)}
		if rpcErr.Code == remoteproto.CodeConflict {
			var v remoteproto.Version
			if json.Unmarshal(rpcErr.Data, &v) == nil && v.Check() == nil {
				r.Version = &v
			}
		}
		return r
	}
	if dc.rpc.Err() != nil || errors.Is(err, jsonrpc.ErrClosed) {
		return fmt.Errorf("%w: the connection dropped", ErrNotConnected)
	}
	return err
}

// search is the link's one search in flight.
type search struct {
	token    string
	onBatch  func([]remoteproto.Match)
	cancel   context.CancelFunc
	matches  int
	bytes    int
	batches  int
	overflow bool
	done     bool
}

// searches holds the link's search; a new one cancels it.
type searches struct {
	mu  sync.Mutex
	cur *search
}

// Search runs a search in params.Folder and calls onBatch with the matches as
// they arrive, checked and bounded: a match the desktop would refuse is
// dropped, and a daemon that sends more than remoteproto.MaxSearchResults
// matches, MaxSearchBytes or more batches than matches could be is cancelled
// and the summary says Truncated. One search runs per link: a new one
// cancels the one that runs (which returns the context's error). params.Token
// is set here. Batches with an unknown token, or arriving after the search
// ended, are dropped.
func (l *DaemonLink) Search(ctx context.Context, params remoteproto.SearchParams, onBatch func([]remoteproto.Match)) (remoteproto.SearchSummary, error) {
	dc, err := l.conn()
	if err != nil {
		return remoteproto.SearchSummary{}, err
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return remoteproto.SearchSummary{}, err
	}
	params.Token = hex.EncodeToString(raw[:])
	if params.MaxResults <= 0 || params.MaxResults > remoteproto.MaxSearchResults {
		params.MaxResults = remoteproto.MaxSearchResults
	}
	if err := params.Check(); err != nil {
		return remoteproto.SearchSummary{}, fmt.Errorf("search: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, remoteproto.SearchWait+5*time.Second)
	defer cancel()
	s := &search{token: params.Token, onBatch: onBatch, cancel: cancel}
	l.searches.mu.Lock()
	if old := l.searches.cur; old != nil {
		old.cancel()
	}
	l.searches.cur = s
	l.searches.mu.Unlock()
	defer func() {
		l.searches.mu.Lock()
		s.done = true
		if l.searches.cur == s {
			l.searches.cur = nil
		}
		l.searches.mu.Unlock()
	}()
	release, err := l.acquire(ctx, dc, false)
	if err != nil {
		return remoteproto.SearchSummary{}, err
	}
	defer release()
	var sum remoteproto.SearchSummary
	err = mapCallError(dc, dc.rpc.Call(ctx, remoteproto.MethodSearch, params, &sum))
	l.searches.mu.Lock()
	overflow, matches := s.overflow, s.matches
	l.searches.mu.Unlock()
	if overflow {
		return remoteproto.SearchSummary{Matches: matches, Truncated: true}, nil
	}
	if err != nil {
		return remoteproto.SearchSummary{}, err
	}
	if err := sum.Check(); err != nil {
		return remoteproto.SearchSummary{}, fmt.Errorf("search summary: %w", err)
	}
	return sum, nil
}

// onSearchBatch routes a search.batch, on the reading goroutine.
func (l *DaemonLink) onSearchBatch(params json.RawMessage) {
	var b remoteproto.SearchBatch
	if json.Unmarshal(params, &b) != nil {
		return
	}
	l.searches.mu.Lock()
	s := l.searches.cur
	if s == nil || s.done || s.overflow || s.token != b.Token {
		l.searches.mu.Unlock()
		return
	}
	s.batches++
	var keep []remoteproto.Match
	for _, m := range b.Matches {
		if m.Check() != nil {
			continue
		}
		if s.matches >= remoteproto.MaxSearchResults || s.bytes+m.Size() > remoteproto.MaxSearchBytes || len(b.Matches) > remoteproto.MaxBatchMatches {
			s.overflow = true
			break
		}
		s.matches++
		s.bytes += m.Size()
		keep = append(keep, m)
	}
	if s.batches > remoteproto.MaxSearchResults {
		s.overflow = true
	}
	if s.overflow {
		s.cancel()
	}
	deliver := s.onBatch
	l.searches.mu.Unlock()
	if len(keep) > 0 && deliver != nil {
		deliver(keep)
	}
}
