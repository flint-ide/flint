// Command hello is the smallest useful Flint extension: a panel with a list
// and a command that shows a message. It speaks JSON-RPC 2.0 over stdin and
// stdout, one message per line, and uses only the standard library.
//
// Build it next to its manifest, then install the folder from Flint
// (Install Extension from Folder…):
//
//	go build -o hello .
package main

import (
	"bufio"
	"encoding/json"
	"log"
	"os"
)

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func main() {
	log.SetFlags(0) // stderr is the extension's log in Settings ▸ Extensions ▸ Show Log
	out := json.NewEncoder(os.Stdout)
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for in.Scan() { // Flint closes stdin after "shutdown": the loop ends and the program exits
		var req message
		if err := json.Unmarshal(in.Bytes(), &req); err != nil {
			log.Printf("ignoring a line that is not JSON: %v", err)
			continue
		}
		if len(req.ID) == 0 {
			continue // a notification: nothing to answer
		}
		// Every request is answered with a result or an error.
		reply := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		switch req.Method {
		case "initialize":
			reply["result"] = map[string]any{"contract": 1, "capabilities": map[string]any{}}
		case "view/resolve":
			reply["result"] = map[string]any{"kind": "list", "items": []any{
				map[string]any{"id": "1", "label": "Hello from Go", "icon": "files"},
			}}
		case "command/execute":
			_ = out.Encode(message{JSONRPC: "2.0", Method: "window/showMessage",
				Params: json.RawMessage(`{"type":"info","message":"Hello!"}`)})
			reply["result"] = nil
		case "shutdown":
			reply["result"] = nil
		default:
			reply["error"] = map[string]any{"code": -32601, "message": "method not found"}
		}
		if err := out.Encode(reply); err != nil {
			log.Fatal(err)
		}
	}
}
