package remotesession

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"time"

	"flint/internal/jsonrpc"
	"flint/internal/remoteproto"
)

// CodeService serves the stage (c) methods (internal/remotecode): language
// servers and debugging in the session's folders. Its errors may carry a
// JSON-RPC code (RPC), as Files' do.
type CodeService interface {
	// Serves reports whether the service answers method.
	Serves(method string) bool
	// Call serves one request: it decodes params strictly, checks the folder
	// with inFolder and the paths, and enforces its own limits. ctx ends when
	// the desktop cancels the request.
	Call(ctx context.Context, method string, params json.RawMessage, inFolder func(folder string) bool) (any, error)
	// Close stops every server and the debug session.
	Close()
}

// handleCode serves one stage (c) request: after hello, within the method's
// time limit, one of the four in flight like every request. It logs the
// method, the kind of the result and the time, never a path, a text, an
// expression or a value. These methods never ask the desktop a question: they
// take no part in inCall, so a ui.confirm during one is refused.
func (s *Session) handleCode(ctx context.Context, method string, params json.RawMessage) (any, error) {
	s.mu.Lock()
	hello, folders, code := s.hello, s.folders, s.code
	s.mu.Unlock()
	if !hello {
		return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidRequest, "say hello first")
	}
	if code == nil || !code.Serves(method) {
		return nil, jsonrpc.Errorf(jsonrpc.CodeMethodNotFound, "method not found: %s", method)
	}
	ctx, cancel := context.WithTimeout(ctx, remoteproto.MethodWait(method))
	defer cancel()
	start := time.Now()
	res, err := code.Call(ctx, method, params, func(folder string) bool {
		return slices.ContainsFunc(folders, func(f remoteproto.Folder) bool { return f.Path == folder })
	})
	slog.Info("remote code", "method", method, "result", resultKind(err), "ms", time.Since(start).Milliseconds())
	return res, rpcError(err)
}
