package remotesession

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"flint/internal/cli"
	"flint/internal/jsonrpc"
	"flint/internal/remoteproto"
)

// fakeFiles records what reached it and answers from fields.
type fakeFiles struct {
	mu       sync.Mutex
	calls    []string
	block    chan struct{} // when set, List waits on it
	started  chan struct{}
	err      error
	search   func(ctx context.Context, p remoteproto.SearchParams, emit func([]remoteproto.Match)) (remoteproto.SearchSummary, error)
	lateEmit func([]remoteproto.Match)
}

type codedErr struct {
	code int
	data any
}

func (e codedErr) Error() string   { return "refused: /secret/path" }
func (e codedErr) RPC() (int, any) { return e.code, e.data }

func (f *fakeFiles) note(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *fakeFiles) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.calls) }

func (f *fakeFiles) List(ctx context.Context, folder, path string) (remoteproto.ListResult, error) {
	f.note("list " + folder + " " + path)
	if f.block != nil {
		if f.started != nil {
			f.started <- struct{}{}
		}
		select {
		case <-f.block:
		case <-ctx.Done():
			return remoteproto.ListResult{}, ctx.Err()
		}
	}
	return remoteproto.ListResult{Entries: []remoteproto.Entry{{Name: "a", Kind: "file"}}}, f.err
}
func (f *fakeFiles) Stat(context.Context, string, string) (remoteproto.StatResult, error) {
	f.note("stat")
	return remoteproto.StatResult{Kind: "file"}, f.err
}
func (f *fakeFiles) Read(context.Context, string, string) (remoteproto.ReadResult, error) {
	f.note("read")
	return remoteproto.ReadResult{}, f.err
}
func (f *fakeFiles) Write(_ context.Context, _ string, p remoteproto.WriteParams) (remoteproto.Version, error) {
	f.note("write " + p.Path)
	return remoteproto.Version{Version: "sha256:" + strings.Repeat("a", 64)}, f.err
}
func (f *fakeFiles) Search(ctx context.Context, p remoteproto.SearchParams, emit func([]remoteproto.Match)) (remoteproto.SearchSummary, error) {
	f.note("search")
	f.lateEmit = emit
	if f.search != nil {
		return f.search(ctx, p, emit)
	}
	emit([]remoteproto.Match{{Path: "a", Line: 1, Text: "x"}})
	return remoteproto.SearchSummary{Matches: 1}, f.err
}
func (f *fakeFiles) GitStatus(context.Context, string) (remoteproto.GitStatus, error) {
	f.note("git.status")
	return remoteproto.GitStatus{}, f.err
}
func (f *fakeFiles) GitShow(context.Context, string, string, string) (remoteproto.ReadResult, error) {
	f.note("git.show")
	return remoteproto.ReadResult{}, f.err
}
func (f *fakeFiles) GitCommit(context.Context, string, string, []string) (remoteproto.GitCommitResult, error) {
	f.note("git.commit")
	return remoteproto.GitCommitResult{Hash: "abc1234"}, f.err
}

var allMethods = map[string]any{
	remoteproto.MethodList:      map[string]any{"folder": "/srv/a", "path": ""},
	remoteproto.MethodStat:      map[string]any{"folder": "/srv/a", "path": "x"},
	remoteproto.MethodRead:      map[string]any{"folder": "/srv/a", "path": "x"},
	remoteproto.MethodWrite:     map[string]any{"folder": "/srv/a", "path": "x", "data": "", "expect": "sha256:" + strings.Repeat("0", 64)},
	remoteproto.MethodSearch:    map[string]any{"folder": "/srv/a", "token": "0123456789abcdef", "query": "q", "maxResults": 5},
	remoteproto.MethodGitStatus: map[string]any{"folder": "/srv/a"},
	remoteproto.MethodGitShow:   map[string]any{"folder": "/srv/a", "path": "x", "rev": "HEAD"},
	remoteproto.MethodGitCommit: map[string]any{"folder": "/srv/a", "message": "m", "paths": []string{"x"}},
}

func TestFilesRefusedBeforeHelloAndOutsideFolders(t *testing.T) {
	ff := &fakeFiles{}
	r := newRigFiles(t, ff)
	for m, p := range allMethods {
		if err := r.call(m, p, nil); err == nil || !strings.Contains(err.Error(), "hello first") {
			t.Errorf("%s before hello: %v", m, err)
		}
	}
	h := r.hello(t)
	if !h.HasFiles() {
		t.Errorf("hello lists %v", h.Methods)
	}
	for m, p := range allMethods {
		bad := map[string]any{}
		for k, v := range p.(map[string]any) {
			bad[k] = v
		}
		bad["folder"] = "/etc"
		if err := r.call(m, bad, nil); err == nil || !strings.Contains(err.Error(), "not a folder") {
			t.Errorf("%s outside the hello folders: %v", m, err)
		}
		bad["folder"] = "/srv/a/../b"
		if err := r.call(m, bad, nil); err == nil {
			t.Errorf("%s with a dotdot folder accepted", m)
		}
	}
	if ff.count() != 0 {
		t.Errorf("Files was reached: %v", ff.calls)
	}
	for m, p := range allMethods {
		if err := r.call(m, p, nil); err != nil {
			t.Errorf("%s: %v", m, err)
		}
	}
	if ff.count() != len(allMethods) {
		t.Errorf("calls %v", ff.calls)
	}
}

func TestFilesRejectBadParams(t *testing.T) {
	ff := &fakeFiles{}
	r := newRigFiles(t, ff)
	r.hello(t)
	cases := map[string]struct {
		method string
		params any
	}{
		"unknown field":    {remoteproto.MethodRead, map[string]any{"folder": "/srv/a", "path": "x", "extra": 1}},
		"traversal":        {remoteproto.MethodRead, map[string]any{"folder": "/srv/a", "path": "../x"}},
		"absolute":         {remoteproto.MethodList, map[string]any{"folder": "/srv/a", "path": "/etc"}},
		"windows":          {remoteproto.MethodStat, map[string]any{"folder": "/srv/a", "path": `C:\x`}},
		"git dir":          {remoteproto.MethodRead, map[string]any{"folder": "/srv/a", "path": ".git/config"}},
		"write no expect":  {remoteproto.MethodWrite, map[string]any{"folder": "/srv/a", "path": "x", "data": "", "expect": ""}},
		"write bad base64": {remoteproto.MethodWrite, map[string]any{"folder": "/srv/a", "path": "x", "data": "***", "expect": "sha256:" + strings.Repeat("0", 64)}},
		"show rev":         {remoteproto.MethodGitShow, map[string]any{"folder": "/srv/a", "path": "x", "rev": "--output=/tmp/x"}},
		"commit path":      {remoteproto.MethodGitCommit, map[string]any{"folder": "/srv/a", "message": "m", "paths": []string{".git/hooks/x"}}},
		"search token":     {remoteproto.MethodSearch, map[string]any{"folder": "/srv/a", "token": "", "query": "q"}},
		"status unknown":   {remoteproto.MethodGitStatus, map[string]any{"folder": "/srv/a", "all": true}},
	}
	for name, c := range cases {
		err := r.call(c.method, c.params, nil)
		var rpc *jsonrpc.Error
		if !errors.As(err, &rpc) || rpc.Code != jsonrpc.CodeInvalidParams {
			t.Errorf("%s: %v", name, err)
		}
	}
	if ff.count() != 0 {
		t.Errorf("Files was reached: %v", ff.calls)
	}
}

func TestFilesWithoutFilesAreNotFound(t *testing.T) {
	r := newRig(t)
	h := r.hello(t)
	if len(h.Methods) != 0 || h.HasFiles() {
		t.Errorf("methods %v", h.Methods)
	}
	for m, p := range allMethods {
		err := r.call(m, p, nil)
		var rpc *jsonrpc.Error
		if !errors.As(err, &rpc) || rpc.Code != jsonrpc.CodeMethodNotFound {
			t.Errorf("%s: %v", m, err)
		}
	}
}

func TestFilesErrorsKeepTheirCodes(t *testing.T) {
	ver := remoteproto.Version{Version: "sha256:" + strings.Repeat("b", 64), Size: 7}
	for name, tc := range map[string]struct {
		err  error
		code int
	}{
		"conflict": {codedErr{remoteproto.CodeConflict, ver}, remoteproto.CodeConflict},
		"refused":  {codedErr{remoteproto.CodeRefused, nil}, remoteproto.CodeRefused},
		"large":    {codedErr{remoteproto.CodeTooLarge, nil}, remoteproto.CodeTooLarge},
		"other":    {errors.New("open /home/secret/file: boom"), jsonrpc.CodeInternal},
	} {
		ff := &fakeFiles{err: tc.err}
		r := newRigFiles(t, ff)
		r.hello(t)
		err := r.call(remoteproto.MethodWrite, allMethods[remoteproto.MethodWrite], nil)
		var rpc *jsonrpc.Error
		if !errors.As(err, &rpc) || rpc.Code != tc.code {
			t.Fatalf("%s: %v", name, err)
		}
		if name == "other" && strings.Contains(rpc.Message, "secret") {
			t.Errorf("an internal error's text was sent: %q", rpc.Message)
		}
		if name == "conflict" {
			var got remoteproto.Version
			if json.Unmarshal(rpc.Data, &got) != nil || got != ver {
				t.Errorf("conflict data %s", rpc.Data)
			}
		}
	}
}

func TestSearchBatchesOnlyWhileInFlight(t *testing.T) {
	ff := &fakeFiles{}
	r := newRigFiles(t, ff)
	r.hello(t)
	var sum remoteproto.SearchSummary
	if err := r.call(remoteproto.MethodSearch, allMethods[remoteproto.MethodSearch], &sum); err != nil || sum.Matches != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	// The batch arrives before the reply on the same connection.
	r.mu.Lock()
	n := len(r.batches)
	first := ""
	if n > 0 {
		first = r.batches[0]
	}
	r.mu.Unlock()
	if n != 1 || !strings.Contains(first, `"token":"0123456789abcdef"`) {
		t.Fatalf("batches %v", r.batches)
	}
	// A batch emitted after the request returned is dropped.
	ff.lateEmit([]remoteproto.Match{{Path: "late", Line: 1, Text: "x"}})
	time.Sleep(50 * time.Millisecond)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.batches) != 1 {
		t.Errorf("a batch was sent after the search ended: %v", r.batches)
	}
}

func TestFilesTakeInFlightPlacesAndNeverAsk(t *testing.T) {
	ff := &fakeFiles{block: make(chan struct{}), started: make(chan struct{}, 16)}
	r := newRigFiles(t, ff)
	r.hello(t)
	errs := make(chan error, remoteproto.MaxInFlight+1)
	for range remoteproto.MaxInFlight {
		go func() { errs <- r.call(remoteproto.MethodList, allMethods[remoteproto.MethodList], nil) }()
	}
	for range remoteproto.MaxInFlight {
		select {
		case <-ff.started:
		case <-time.After(5 * time.Second):
			t.Fatal("calls did not start")
		}
	}
	// The fifth is refused at once: the four places are taken.
	err := r.call(remoteproto.MethodList, allMethods[remoteproto.MethodList], nil)
	if err == nil {
		t.Error("a fifth call was served")
	}
	// A stage (b) call is not a command in flight: a question is answered no, never sent.
	if r.sess.confirm(context.Background(), cli.Question{Title: "t", Message: "m", OK: "ok"}) {
		t.Error("a question was asked while only file calls ran")
	}
	r.mu.Lock()
	asked := len(r.confirms)
	r.mu.Unlock()
	if asked != 0 {
		t.Errorf("%d ui.confirm sent", asked)
	}
	close(ff.block)
	for range remoteproto.MaxInFlight {
		<-errs
	}
}
