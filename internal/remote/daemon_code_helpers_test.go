//go:build unix

package remote

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"flint/internal/jsonrpc"
	"flint/internal/remoteproto"
)

// fakeCode answers the stage (c) methods the tests need, from the fake
// daemon's end of the protocol.
func fakeCode(ctx context.Context, rpc *jsonrpc.Conn, method string, params json.RawMessage) (any, error) {
	dir := os.Getenv("FAKE_SSH_DIR")
	switch method {
	case remoteproto.MethodLSPReferences:
		// Holds its place until the test creates the release file.
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(dir, "release")); err == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		return remoteproto.LocationsResult{Locations: []remoteproto.Location{{Path: "a.go"}}}, nil
	case remoteproto.MethodLSPHover:
		var p remoteproto.DocPos
		_ = json.Unmarshal(params, &p)
		switch p.Path {
		case "asks": // a stage (c) call that asks a question: answered no, never shown
			var res remoteproto.ConfirmResult
			answer := "error"
			if err := rpc.Call(ctx, remoteproto.MethodConfirm, remoteproto.ConfirmParams{Title: "hover", OK: "ok"}, &res); err == nil {
				answer = strconv.FormatBool(res.Yes)
			}
			return remoteproto.HoverResult{Text: answer}, nil
		case "notices": // notifications, good and bad
			_ = rpc.Notify(remoteproto.NotifyDiagnostics, remoteproto.DiagnosticsNotice{Folder: "/srv/a", Path: "a.go", Diagnostics: []remoteproto.Diagnostic{{Severity: 1, Message: "m\x1b[31m"}}})
			_ = rpc.Notify(remoteproto.NotifyDiagnostics, remoteproto.DiagnosticsNotice{Folder: "/srv/a", Path: "../etc/passwd"})
			_ = rpc.Notify(remoteproto.NotifyDiagnostics, remoteproto.DiagnosticsNotice{Folder: "/etc", Path: "passwd"})
			_ = rpc.Notify(remoteproto.NotifyLSPStatus, remoteproto.StatusNotice{Folder: "/srv/a", Language: "go", State: remoteproto.StateRestricted, Message: "Restricted \x1b[31mMode"})
			_ = rpc.Notify(remoteproto.NotifyLSPStatus, remoteproto.StatusNotice{Folder: "/srv/a", Language: "go", State: "exploding"})
			_ = rpc.Notify(remoteproto.NotifyDiagnostics, "not an object")
		}
		return remoteproto.HoverResult{Text: "ok"}, nil
	case remoteproto.MethodDapStart:
		var p remoteproto.DebugStartParams
		_ = json.Unmarshal(params, &p)
		ev := func(session, name string, body any) {
			_ = rpc.Notify(remoteproto.NotifyDapEvent, remoteproto.NewDebugEvent(session, 1, name, body))
		}
		go func() {
			time.Sleep(50 * time.Millisecond) // after the reply
			switch p.Config {
			case "flood":
				for range remoteproto.MaxDebugEvents + 50 {
					ev(p.Session, "continued", remoteproto.ContinuedBody{ThreadID: 1})
				}
			case "outputflood":
				chunk := make([]byte, 60<<10)
				for i := range chunk {
					chunk[i] = 'x'
				}
				for range 25 {
					ev(p.Session, "output", remoteproto.OutputBody{Category: "stdout", Output: string(chunk)})
				}
			default:
				ev("someoneelse", "stopped", remoteproto.StoppedBody{Reason: "breakpoint"}) // not a session of this link
				ev(p.Session, "stopped", remoteproto.StoppedBody{Reason: "breakpoint", ThreadID: 1})
				ev(p.Session, "output", remoteproto.OutputBody{Category: "stdout", Output: "hi\x1b[31m\n"})
				_ = rpc.Notify(remoteproto.NotifyDapEvent, map[string]any{"session": p.Session, "seq": 9, "name": "weird", "body": map[string]any{}})
				_ = rpc.Notify(remoteproto.NotifyDapEvent, map[string]any{"session": p.Session, "seq": 10, "name": "stopped", "body": "bad"})
				if p.Config == "ends" {
					ev(p.Session, "terminated", nil)
					ev(p.Session, "ended", remoteproto.EndedBody{})
					ev(p.Session, "stopped", remoteproto.StoppedBody{Reason: "after the end"})
				}
			}
		}()
		return remoteproto.DebugStartResult{Adapter: "debugpy"}, nil
	case remoteproto.MethodDapStop:
		var p remoteproto.SessionParams
		_ = json.Unmarshal(params, &p)
		_ = os.WriteFile(filepath.Join(dir, "stop."+p.Session), nil, 0o644)
		return struct{}{}, nil
	}
	return struct{}{}, nil
}
