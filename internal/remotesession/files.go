package remotesession

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"flint/internal/jsonrpc"
	"flint/internal/remoteproto"
)

// Files serves the stage (b) methods for a folder: internal/remotefs. Its
// errors may carry a JSON-RPC code (RPC); any other error is an internal one
// whose text is not sent.
type Files interface {
	List(ctx context.Context, folder, path string) (remoteproto.ListResult, error)
	Stat(ctx context.Context, folder, path string) (remoteproto.StatResult, error)
	Read(ctx context.Context, folder, path string) (remoteproto.ReadResult, error)
	Write(ctx context.Context, folder string, p remoteproto.WriteParams) (remoteproto.Version, error)
	Search(ctx context.Context, p remoteproto.SearchParams, emit func([]remoteproto.Match)) (remoteproto.SearchSummary, error)
	GitStatus(ctx context.Context, folder string) (remoteproto.GitStatus, error)
	GitShow(ctx context.Context, folder, rev, path string) (remoteproto.ReadResult, error)
	GitCommit(ctx context.Context, folder, message string, paths []string) (remoteproto.GitCommitResult, error)
}

// handleFiles serves one stage (b) request: after hello, with params decoded
// strictly, the folder one of hello's and the path of a valid shape, within
// the method's time limit. It logs the method, the kind of the result and the
// time, never a path, a query, a message or contents. Stage (b) methods never
// ask the desktop a question: they take no part in inCall.
func (s *Session) handleFiles(ctx context.Context, method string, params json.RawMessage) (any, error) {
	s.mu.Lock()
	hello, folders := s.hello, s.folders
	s.mu.Unlock()
	if !hello {
		return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidRequest, "say hello first")
	}
	start := time.Now()
	res, err := s.serveFiles(ctx, method, params, func(folder string) bool {
		return slices.ContainsFunc(folders, func(f remoteproto.Folder) bool { return f.Path == folder })
	})
	slog.Info("remote files", "method", method, "result", resultKind(err), "ms", time.Since(start).Milliseconds())
	return res, rpcError(err)
}

func (s *Session) serveFiles(ctx context.Context, method string, params json.RawMessage, inHello func(string) bool) (any, error) {
	files := s.cfg.Files
	bad := func(err error) error { return jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "invalid request: %v", err) }
	decode := func(v any, folder func() string, check func() error) error {
		if err := strictDecode(params, v); err != nil {
			return bad(err)
		}
		if !inHello(folder()) {
			return jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "not a folder of this daemon")
		}
		if err := check(); err != nil {
			return bad(err)
		}
		return nil
	}
	wait := remoteproto.ReadWait
	if method == remoteproto.MethodGitCommit {
		wait = remoteproto.CommitWait
	}
	if method != remoteproto.MethodSearch { // a search has its own bound
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	switch method {
	case remoteproto.MethodList, remoteproto.MethodStat, remoteproto.MethodRead:
		var p remoteproto.Target
		if err := decode(&p, func() string { return p.Folder }, func() error { return p.Check() }); err != nil {
			return nil, err
		}
		switch method {
		case remoteproto.MethodList:
			return files.List(ctx, p.Folder, p.Path)
		case remoteproto.MethodStat:
			return files.Stat(ctx, p.Folder, p.Path)
		}
		return files.Read(ctx, p.Folder, p.Path)
	case remoteproto.MethodWrite:
		var p remoteproto.WriteParams
		if err := decode(&p, func() string { return p.Folder }, func() error { return p.Check() }); err != nil {
			return nil, err
		}
		return files.Write(ctx, p.Folder, p)
	case remoteproto.MethodSearch:
		var p remoteproto.SearchParams
		if err := decode(&p, func() string { return p.Folder }, func() error { return p.Check() }); err != nil {
			return nil, err
		}
		return s.search(ctx, p)
	case remoteproto.MethodGitStatus:
		var p struct {
			Folder string `json:"folder"`
		}
		if err := decode(&p, func() string { return p.Folder }, func() error { return nil }); err != nil {
			return nil, err
		}
		return files.GitStatus(ctx, p.Folder)
	case remoteproto.MethodGitShow:
		var p remoteproto.GitShowParams
		if err := decode(&p, func() string { return p.Folder }, func() error { return p.Check() }); err != nil {
			return nil, err
		}
		return files.GitShow(ctx, p.Folder, p.Rev, p.Path)
	case remoteproto.MethodGitCommit:
		var p remoteproto.GitCommitParams
		if err := decode(&p, func() string { return p.Folder }, func() error { return p.Check() }); err != nil {
			return nil, err
		}
		return files.GitCommit(ctx, p.Folder, p.Message, p.Paths)
	}
	return nil, jsonrpc.Errorf(jsonrpc.CodeMethodNotFound, "method not found: %s", method)
}

// search runs a search, sending its matches as search.batch notifications
// while the request is in flight and none after it returned. A batch that
// cannot be sent (the writer is stuck) ends the search.
func (s *Session) search(ctx context.Context, p remoteproto.SearchParams) (any, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	live := true
	defer func() {
		mu.Lock()
		live = false
		mu.Unlock()
	}()
	sum, err := s.cfg.Files.Search(ctx, p, func(ms []remoteproto.Match) {
		mu.Lock()
		defer mu.Unlock()
		if !live {
			return
		}
		if err := s.cfg.RPC.Notify(remoteproto.NotifySearchBatch, remoteproto.SearchBatch{Token: p.Token, Matches: ms}); err != nil {
			live = false
			cancel()
		}
	})
	if err != nil {
		return nil, err
	}
	return sum, nil
}

func resultKind(err error) string {
	if err == nil {
		return "ok"
	}
	var rpc *jsonrpc.Error
	if errors.As(err, &rpc) {
		return "invalid"
	}
	if c, ok := codeOf(err); ok {
		switch c {
		case remoteproto.CodeConflict:
			return "conflict"
		case remoteproto.CodeRefused:
			return "refused"
		case remoteproto.CodeTooLarge:
			return "too large"
		case remoteproto.CodeBusy:
			return "busy"
		}
	}
	return "error"
}

type coded interface{ RPC() (int, any) }

func codeOf(err error) (int, bool) {
	var c coded
	if errors.As(err, &c) {
		code, _ := c.RPC()
		return code, true
	}
	return 0, false
}

// rpcError maps a Files error to a JSON-RPC one: the codes of remoteproto
// with their message (and a conflict's version), a cancellation as such, and
// anything else as a bare internal error whose text stays on the machine.
func rpcError(err error) error {
	if err == nil {
		return nil
	}
	var rpc *jsonrpc.Error
	if errors.As(err, &rpc) {
		return err
	}
	var c coded
	if errors.As(err, &c) {
		code, data := c.RPC()
		e := &jsonrpc.Error{Code: code, Message: remoteproto.Cut(remoteproto.CleanText(err.Error()), 500)}
		if data != nil {
			if b, merr := json.Marshal(data); merr == nil {
				e.Data = b
			}
		}
		return e
	}
	if errors.Is(err, context.Canceled) {
		return jsonrpc.Errorf(jsonrpc.CodeCancelled, "cancelled")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return jsonrpc.Errorf(jsonrpc.CodeInternal, "timed out on the machine")
	}
	return jsonrpc.Errorf(jsonrpc.CodeInternal, "failed on the machine")
}
