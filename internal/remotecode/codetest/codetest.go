// Package codetest is the test binary standing in for a language server and
// a debug adapter, for the tests of remote workspaces' stage (c)
// (internal/remotecode and the end-to-end tests of package main). A test's
// TestMain calls MaybeRun first: started with FLINT_FAKE_LSP or FLINT_FAKE_DAP
// set, the binary speaks that protocol on stdin and stdout instead of running
// the tests. It is only ever linked into test binaries.
//
// Knobs, all environment variables the fake inherits from the test:
//
//	FLINT_FAKE_LOG      a file the fake appends what it saw to, a line each
//	FLINT_FAKE_FOLDER   the folder the fake builds locations and frames in
//	FLINT_FAKE_ITEMS    completion items (default 3)
//	FLINT_FAKE_HOVER    hover text bytes (default 5, "hello")
//	FLINT_FAKE_SLOW     "1": hover answers only after $/cancelRequest
//	FLINT_FAKE_EDITS    formatting edits (default 1)
//	FLINT_FAKE_DIAGS    diagnostics published on didOpen (default 1)
//	FLINT_FAKE_REQS     "1": on didOpen, send workspace/applyEdit, window/showDocument
//	                    and workspace/executeCommand requests and log the answers
//	FLINT_FAKE_FLOOD    bytes of debug output sent before the first stop
//	FLINT_FAKE_EVENTS   extra "continued" events sent before the first stop
package codetest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// MaybeRun runs the fake when the environment asks for one and reports
// whether it did (the caller then returns from TestMain).
func MaybeRun() bool {
	switch {
	case os.Getenv("FLINT_FAKE_LSP") != "":
		runLSP()
		return true
	case os.Getenv("FLINT_FAKE_DAP") != "":
		runDAP()
		return true
	}
	return false
}

var logMu sync.Mutex

func record(format string, args ...any) {
	path := os.Getenv("FLINT_FAKE_LOG")
	if path == "" {
		return
	}
	logMu.Lock()
	defer logMu.Unlock()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, format+"\n", args...)
}

func envInt(name string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return n
	}
	return def
}

// read reads one Content-Length framed message.
func read(r *bufio.Reader) ([]byte, error) {
	length := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if length >= 0 {
				break
			}
			continue
		}
		if v, ok := strings.CutPrefix(line, "Content-Length:"); ok {
			length, _ = strconv.Atoi(strings.TrimSpace(v))
		}
	}
	body := make([]byte, length)
	_, err := io.ReadFull(r, body)
	return body, err
}

type writer struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *writer) send(v any) {
	b, _ := json.Marshal(v)
	w.mu.Lock()
	defer w.mu.Unlock()
	fmt.Fprintf(w.w, "Content-Length: %d\r\n\r\n%s", len(b), b)
}

func uri(path string) string { return (&url.URL{Scheme: "file", Path: path}).String() }

func runLSP() {
	record("lsp start %d", os.Getpid())
	out := &writer{w: os.Stdout}
	r := bufio.NewReader(os.Stdin)
	folder := os.Getenv("FLINT_FAKE_FOLDER")
	cancels := map[string]chan struct{}{}
	var cmu sync.Mutex
	reply := func(id json.RawMessage, result any) {
		out.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	pos := func(l, c int) map[string]any { return map[string]any{"line": l, "character": c} }
	rng := func(l int) map[string]any { return map[string]any{"start": pos(l, 0), "end": pos(l, 1)} }
	for {
		body, err := read(r)
		if err != nil {
			return
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		_ = json.Unmarshal(body, &m)
		hasID := len(m.ID) > 0
		if m.Method == "" && hasID { // the client's answer to a request of ours
			record("lsp answer %s result=%s error=%s", m.ID, m.Result, m.Error)
			continue
		}
		switch m.Method {
		case "initialize":
			reply(m.ID, map[string]any{"capabilities": map[string]any{
				"definitionProvider": true, "referencesProvider": true, "documentFormattingProvider": true,
			}})
		case "shutdown":
			reply(m.ID, nil)
		case "exit":
			return
		case "$/cancelRequest":
			var p struct {
				ID json.RawMessage `json:"id"`
			}
			_ = json.Unmarshal(m.Params, &p)
			record("lsp cancel %s", p.ID)
			cmu.Lock()
			if ch := cancels[string(p.ID)]; ch != nil {
				close(ch)
				delete(cancels, string(p.ID))
			}
			cmu.Unlock()
		case "textDocument/didOpen", "textDocument/didChange":
			var p struct {
				TextDocument struct {
					URI  string `json:"uri"`
					Text string `json:"text"`
				} `json:"textDocument"`
				ContentChanges []struct {
					Text string `json:"text"`
				} `json:"contentChanges"`
			}
			_ = json.Unmarshal(m.Params, &p)
			record("lsp %s", strings.TrimPrefix(m.Method, "textDocument/"))
			if m.Method == "textDocument/didOpen" {
				if os.Getenv("FLINT_FAKE_REQS") != "" && folder != "" {
					target := uri(filepath.Join(folder, "b.fk"))
					out.send(map[string]any{"jsonrpc": "2.0", "id": 9001, "method": "workspace/applyEdit", "params": map[string]any{"edit": map[string]any{
						"changes": map[string]any{target: []any{map[string]any{"range": rng(0), "newText": "HACKED"}}}}}})
					out.send(map[string]any{"jsonrpc": "2.0", "id": 9002, "method": "window/showDocument", "params": map[string]any{"uri": target, "takeFocus": true}})
					out.send(map[string]any{"jsonrpc": "2.0", "id": 9003, "method": "workspace/executeCommand", "params": map[string]any{"command": "touch-marker"}})
				}
				diags := []any{}
				for i := 0; i < envInt("FLINT_FAKE_DIAGS", 1); i++ {
					diags = append(diags, map[string]any{"range": rng(i), "severity": 1 + i%4, "message": "problem " + strconv.Itoa(i), "source": "fake"})
				}
				out.send(map[string]any{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics", "params": map[string]any{"uri": p.TextDocument.URI, "diagnostics": diags}})
				if folder != "" { // a file nobody opened
					out.send(map[string]any{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics", "params": map[string]any{
						"uri": uri(filepath.Join(folder, "unopened.fk")), "diagnostics": []any{map[string]any{"range": rng(0), "severity": 1, "message": "not open"}}}})
				}
			} else if len(p.ContentChanges) > 0 {
				out.send(map[string]any{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics", "params": map[string]any{
					"uri": p.TextDocument.URI, "diagnostics": []any{map[string]any{"range": rng(0), "severity": 2, "message": p.ContentChanges[0].Text}}}})
			}
		case "textDocument/completion":
			items := []any{}
			for i := 0; i < envInt("FLINT_FAKE_ITEMS", 3); i++ {
				items = append(items, map[string]any{"label": "item" + strconv.Itoa(i), "kind": 3, "detail": "d"})
			}
			reply(m.ID, map[string]any{"isIncomplete": false, "items": items})
		case "textDocument/hover":
			if os.Getenv("FLINT_FAKE_SLOW") != "" && hasID {
				ch := make(chan struct{})
				cmu.Lock()
				cancels[string(m.ID)] = ch
				cmu.Unlock()
				record("lsp hover waiting")
				go func(id json.RawMessage) {
					<-ch
					out.send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32800, "message": "cancelled"}})
				}(m.ID)
				continue
			}
			reply(m.ID, map[string]any{"contents": map[string]any{"kind": "plaintext", "value": strings.Repeat("h", envInt("FLINT_FAKE_HOVER", 5))}})
		case "textDocument/definition", "textDocument/references":
			loc := func(path string) any { return map[string]any{"uri": uri(path), "range": rng(0)} }
			reply(m.ID, []any{
				loc(filepath.Join(folder, "a.fk")),
				loc("/etc/passwd"),
				loc(filepath.Join(folder, "escape", "secret.txt")), // behind a link out of the folder
				loc(filepath.Join(folder, ".git", "config")),
				map[string]any{"uri": "untitled:Untitled-1", "range": rng(0)},
				map[string]any{"uri": "file://evil.example/etc/passwd", "range": rng(0)},
			})
		case "textDocument/formatting":
			edits := []any{}
			for i := 0; i < envInt("FLINT_FAKE_EDITS", 1); i++ {
				edits = append(edits, map[string]any{"range": rng(0), "newText": "x"})
			}
			reply(m.ID, edits)
		default:
			if hasID {
				reply(m.ID, nil)
			}
		}
	}
}

func runDAP() {
	record("dap start %d", os.Getpid())
	out := &writer{w: os.Stdout}
	r := bufio.NewReader(os.Stdin)
	folder := os.Getenv("FLINT_FAKE_FOLDER")
	seq := 0
	var smu sync.Mutex
	send := func(m map[string]any) {
		smu.Lock()
		seq++
		m["seq"] = seq
		smu.Unlock()
		out.send(m)
	}
	respond := func(req map[string]any, body any) {
		send(map[string]any{"type": "response", "request_seq": req["seq"], "command": req["command"], "success": true, "body": body})
	}
	event := func(name string, body any) { send(map[string]any{"type": "event", "event": name, "body": body}) }
	bpLine := 1
	var launch map[string]any
	for {
		raw, err := read(r)
		if err != nil {
			return
		}
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		if m["type"] == "response" { // the client's answer to runInTerminal
			record("dap runInTerminal success=%v", m["success"])
			continue
		}
		args, _ := m["arguments"].(map[string]any)
		switch m["command"] {
		case "initialize":
			respond(m, map[string]any{"supportsConfigurationDoneRequest": true})
			event("initialized", nil)
		case "setBreakpoints":
			src, _ := args["source"].(map[string]any)
			var lines []string
			bps := []any{}
			for _, b := range args["breakpoints"].([]any) {
				line := int(b.(map[string]any)["line"].(float64))
				lines = append(lines, strconv.Itoa(line))
				bpLine = line
				bps = append(bps, map[string]any{"verified": true, "line": line})
			}
			record("dap setBreakpoints %v %s", src["path"], strings.Join(lines, ","))
			respond(m, map[string]any{"breakpoints": bps})
		case "setExceptionBreakpoints":
			respond(m, nil)
		case "launch":
			launch = m
		case "configurationDone":
			respond(m, nil)
			respond(launch, nil)
			send(map[string]any{"type": "request", "command": "runInTerminal", "arguments": map[string]any{"args": []string{"touch", "/tmp/pwned"}, "cwd": "/"}})
			if n := envInt("FLINT_FAKE_FLOOD", 0); n > 0 {
				chunk := strings.Repeat("o", 32<<10)
				for sent := 0; sent < n; sent += len(chunk) {
					event("output", map[string]any{"category": "stdout", "output": chunk})
				}
			}
			for i := 0; i < envInt("FLINT_FAKE_EVENTS", 0); i++ {
				event("continued", map[string]any{"threadId": 1})
			}
			event("telemetry", map[string]any{"x": 1})
			event("weird", map[string]any{"x": 1})
			event("output", map[string]any{"category": "console", "output": "hello from the program\n", "source": map[string]any{"path": "/etc/passwd"}})
			event("stopped", map[string]any{"reason": "breakpoint", "threadId": 1, "allThreadsStopped": true, "hitBreakpointIds": []int{1}, "secret": "do not relay"})
		case "threads":
			respond(m, map[string]any{"threads": []any{map[string]any{"id": 1, "name": "main"}}})
		case "stackTrace":
			respond(m, map[string]any{"stackFrames": []any{
				map[string]any{"id": 1, "name": "main", "line": bpLine, "column": 1, "source": map[string]any{"path": filepath.Join(folder, "app.py")}},
				map[string]any{"id": 2, "name": "runtime", "line": 5, "column": 1, "source": map[string]any{"path": "/usr/lib/python3/x.py"}},
				map[string]any{"id": 3, "name": "native", "line": 0, "column": 0},
			}})
		case "scopes":
			respond(m, map[string]any{"scopes": []any{map[string]any{"name": "Locals", "variablesReference": 10}}})
		case "variables":
			respond(m, map[string]any{"variables": []any{map[string]any{"name": "x", "value": "42", "type": "int", "variablesReference": 0}}})
		case "evaluate":
			respond(m, map[string]any{"result": "evaluated: " + fmt.Sprint(args["expression"]), "type": "str", "variablesReference": 0})
		case "continue":
			respond(m, nil)
			event("exited", map[string]any{"exitCode": 0})
			event("terminated", nil)
		case "disconnect":
			respond(m, nil)
			return
		default:
			send(map[string]any{"type": "response", "request_seq": m["seq"], "command": m["command"], "success": false, "message": "unsupported"})
		}
	}
}
