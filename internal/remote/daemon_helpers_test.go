//go:build unix

package remote

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"flint/internal/jsonrpc"
	"flint/internal/remoteproto"
	"flint/internal/settings"
)

// fakeSSHDaemonScript stands in for ssh when the command is the bridge: like
// fakeSSHScript, it fails the ways ssh and a remote shell do, or becomes the
// "remote" end (this test binary, fakeDaemonMain) on its own stdin and stdout.
const fakeSSHDaemonScript = `#!/bin/sh
d="$FAKE_SSH_DIR"
echo $$ >> "$d/pids"
printf '%s\n' "$@" > "$d/argv.$$"
mode=$(cat "$d/mode" 2>/dev/null)
case "$mode" in
  deny)     echo "Permission denied (publickey)." >&2; exit 255 ;;
  secret)   echo "debug1: token=ghp_0123456789abcdefghijABCDEFGHIJ0123 AKIAABCDEFGHIJKLMNOP" >&2
            echo "Permission denied (publickey)." >&2; exit 255 ;;
  nodaemon) echo "flint: no Flint daemon runs on this machine for /tmp/x: start one with flint daemon --allow-desktop --trust <folder>" >&2; exit 3 ;;
  old)      echo "flint: unknown flag --remote-stdio" >&2; exit 2 ;;
  missing)  echo "sh: flint: command not found" >&2; exit 127 ;;
  refused)  printf '%s\n' '{"jsonrpc":"2.0","method":"remote.refused","params":{"reason":"this daemon does not accept the desktop app: restart it with --allow-desktop"}}'; exit 0 ;;
  hang)     exec sleep 300 ;;
esac
exec "$FLINT_TEST_BIN" --remote-stdio
`

// fakeDaemonMain is the remote end of the protocol in this test binary: a
// hello (its protocol from FAKE_DAEMON_PROTOCOL), and a few commands that
// stand in for the real ones.
func fakeDaemonMain() {
	proto := remoteproto.Protocol
	if v, err := strconv.Atoi(os.Getenv("FAKE_DAEMON_PROTOCOL")); err == nil {
		proto = v
	}
	var rpc *jsonrpc.Conn
	rpc = jsonrpc.New(os.Stdout, jsonrpc.Options{
		MaxMessage: remoteproto.MaxMessage,
		OnRequest: func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			switch method {
			case remoteproto.MethodHello:
				h := remoteproto.HelloResult{
					Protocol: proto, Version: "remote-9", Console: true, Commands: remoteproto.Commands,
					Folders: []remoteproto.Folder{{Path: "/srv/a", Trusted: true}, {Path: "/srv/b"}},
				}
				if os.Getenv("FAKE_DAEMON_NOFILES") == "" {
					h.Methods = remoteproto.Methods
				}
				if os.Getenv("FAKE_DAEMON_CODE") != "" {
					h.Methods = append(append([]string{}, h.Methods...), remoteproto.CodeMethods...)
				}
				return h, nil
			case remoteproto.MethodList, remoteproto.MethodStat, remoteproto.MethodRead, remoteproto.MethodWrite, remoteproto.MethodGitStatus,
				remoteproto.MethodGitShow, remoteproto.MethodGitCommit, remoteproto.MethodSearch:
				return fakeFiles(ctx, rpc, method, params)
			case remoteproto.MethodCLI:
				var p remoteproto.CLIParams
				_ = json.Unmarshal(params, &p)
				return fakeCommand(ctx, rpc, p), nil
			}
			if remoteproto.IsCodeMethod(method) {
				return fakeCode(ctx, rpc, method, params)
			}
			return nil, jsonrpc.Errorf(jsonrpc.CodeMethodNotFound, "no")
		},
	})
	_ = rpc.Serve(os.Stdin)
	os.Exit(0)
}

func fakeCommand(ctx context.Context, rpc *jsonrpc.Conn, p remoteproto.CLIParams) remoteproto.CLIResult {
	switch strings.Join(p.Args[:2], " ") {
	case "run approve":
		if p.Args[2] == "again" { // asks, cancels its question, and asks again
			ask := func(wait time.Duration) string {
				actx, cancel := context.WithTimeout(ctx, wait)
				defer cancel()
				var res remoteproto.ConfirmResult
				if err := rpc.Call(actx, remoteproto.MethodConfirm, remoteproto.ConfirmParams{Title: "Approve?", OK: "Approve"}, &res); err != nil {
					return "cancelled"
				}
				return strconv.FormatBool(res.Yes)
			}
			first := ask(100 * time.Millisecond)
			second := ask(5 * time.Second)
			return remoteproto.CLIResult{Stdout: "first=" + first + " second=" + second + "\n"}
		}
		var res remoteproto.ConfirmResult
		err := rpc.Call(ctx, remoteproto.MethodConfirm, remoteproto.ConfirmParams{
			Title: "Approve this step?\x1b[31m", Message: "Run " + p.Args[2] + "‮ in " + p.Folder, OK: "Approve",
		}, &res)
		if err != nil || !res.Yes {
			return remoteproto.CLIResult{Stderr: "flint: not approved in Flint\n", Exit: 1}
		}
		return remoteproto.CLIResult{Stdout: "approved " + p.Args[2] + "\n"}
	case "run log": // a read that holds its slot until the test creates the release file
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(os.Getenv("FAKE_SSH_DIR"), "release")); err == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		return remoteproto.CLIResult{Stdout: "log\n"}
	case "run show": // a read that asks a question
		var res remoteproto.ConfirmResult
		answer := "error"
		if err := rpc.Call(ctx, remoteproto.MethodConfirm, remoteproto.ConfirmParams{Title: "read", OK: "ok"}, &res); err == nil {
			answer = strconv.FormatBool(res.Yes)
		}
		return remoteproto.CLIResult{Stdout: "answer=" + answer + "\n"}
	case "task list": // a flood of remote.changed
		for i := range 1000 {
			_ = rpc.Notify(remoteproto.NotifyChanged, remoteproto.Changed{Tasks: i%2 == 0, Runs: i%2 == 1, ChatSeqs: map[string]uint64{"abcdefgh": uint64(i)}})
		}
		return remoteproto.CLIResult{Stdout: "[]"}
	case "workflow run":
		return remoteproto.CLIResult{Stdout: "started with " + p.Files["task"] + " in " + p.Folder + "\n"}
	case "chat list":
		_ = rpc.Notify(remoteproto.NotifyChanged, remoteproto.Changed{Runs: true, ChatSeqs: map[string]uint64{"abcdefgh": 3, "bad id": 1}})
		return remoteproto.CLIResult{Stdout: "[]"}
	case "chat stop": // a question asked after the answer left: no command is in flight then
		go func() {
			time.Sleep(100 * time.Millisecond) // the desktop has seen the answer by then (they are on one stream)
			var res remoteproto.ConfirmResult
			err := rpc.Call(context.Background(), remoteproto.MethodConfirm, remoteproto.ConfirmParams{Title: "stray", OK: "ok"}, &res)
			answer := "error"
			if err == nil {
				answer = strconv.FormatBool(res.Yes)
			}
			_ = os.WriteFile(filepath.Join(os.Getenv("FAKE_SSH_DIR"), "stray.answer"), []byte(answer), 0o644)
		}()
		return remoteproto.CLIResult{Stdout: "stopping\n"}
	}
	return remoteproto.CLIResult{Stdout: "ran " + strings.Join(p.Args, " ") + "\n"}
}

// newDaemonEnv is a "remote machine" whose ssh runs the bridge's end.
func newDaemonEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t}
	bin := fakeBin(t, fakeSSHDaemonScript)
	e.fake = t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_SSH_DIR", e.fake)
	t.Setenv("FLINT_TEST_BIN", exe)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return e
}

func testMachineWith(target string) settings.Machine {
	m := testMachine()
	m.Target = target
	return m
}

// fakeFiles answers the stage (b) methods the tests need.
func fakeFiles(ctx context.Context, rpc *jsonrpc.Conn, method string, params json.RawMessage) (any, error) {
	ver := remoteproto.Version{Version: "sha256:" + strings.Repeat("c", 64), Size: 4}
	switch method {
	case remoteproto.MethodRead:
		var p remoteproto.Target
		_ = json.Unmarshal(params, &p)
		if p.Path == "asks" { // a read that asks a question: it is answered no, never shown
			var res remoteproto.ConfirmResult
			answer := "error"
			if err := rpc.Call(ctx, remoteproto.MethodConfirm, remoteproto.ConfirmParams{Title: "read", OK: "ok"}, &res); err == nil {
				answer = strconv.FormatBool(res.Yes)
			}
			return remoteproto.ReadResult{Data: base64.StdEncoding.EncodeToString([]byte(answer)), Size: int64(len(answer))}, nil
		}
		return remoteproto.ReadResult{Data: base64.StdEncoding.EncodeToString([]byte("text")), Size: 4, Version: ver.Version}, nil
	case remoteproto.MethodWrite:
		var p remoteproto.WriteParams
		_ = json.Unmarshal(params, &p)
		switch p.Path {
		case "conflict":
			b, _ := json.Marshal(ver)
			return nil, &jsonrpc.Error{Code: remoteproto.CodeConflict, Message: "the file changed", Data: b}
		case "refused":
			return nil, &jsonrpc.Error{Code: remoteproto.CodeRefused, Message: "outside \x1b[31mthe folder"}
		case "large":
			return nil, &jsonrpc.Error{Code: remoteproto.CodeTooLarge, Message: "too large"}
		}
		return ver, nil
	case remoteproto.MethodList:
		return remoteproto.ListResult{Entries: []remoteproto.Entry{{Name: "a.txt", Kind: "file", Size: 4}, {Name: "..", Kind: "dir"}}}, nil
	case remoteproto.MethodSearch:
		var p remoteproto.SearchParams
		_ = json.Unmarshal(params, &p)
		note := func(token string, n int, text string) {
			ms := make([]remoteproto.Match, n)
			for i := range ms {
				ms[i] = remoteproto.Match{Path: "f.txt", Line: i + 1, Text: text, Ranges: []remoteproto.Range{{Start: 0, End: 1}}}
			}
			_ = rpc.Notify(remoteproto.NotifySearchBatch, remoteproto.SearchBatch{Token: token, Matches: ms})
		}
		switch p.Query {
		case "flood": // far past the bounds
			for range 40 {
				if ctx.Err() != nil {
					break
				}
				note(p.Token, remoteproto.MaxBatchMatches, "x")
			}
			<-ctx.Done()
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeCancelled, Message: "cancelled"}
		case "hold":
			<-ctx.Done()
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeCancelled, Message: "cancelled"}
		}
		note(p.Token, 2, "x")
		note("ffffffffffffffff", 2, "x") // another token
		note(p.Token, 1, "bad\x1bcontrol")
		return remoteproto.SearchSummary{Matches: 4, Files: 1, Engine: "fake"}, nil
	}
	return nil, jsonrpc.Errorf(jsonrpc.CodeMethodNotFound, "no")
}
