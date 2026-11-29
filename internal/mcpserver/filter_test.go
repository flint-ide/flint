package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"
)

// A token issued with a filter lists and calls only the tools it allows; a
// call to another tool fails as an unknown tool. A token without a filter
// still sees every tool.
func TestEndpointForFiltersTools(t *testing.T) {
	other := echoTool()
	other.Name = "other"
	s := newTestServer(t, Options{Tools: func() []Tool { return []Tool{echoTool(), other} }})
	root := t.TempDir()
	url, token, revoke, err := s.EndpointFor(root, nil, func(name string) bool { return name == "echo" })
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	_, all, revokeAll, err := s.Endpoint(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer revokeAll()
	names := func(token string) []string {
		r := call(t, url, token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		var out struct{ Tools []struct{ Name string } }
		if err := json.Unmarshal(r.Result, &out); err != nil {
			t.Fatal(err)
		}
		var n []string
		for _, tl := range out.Tools {
			n = append(n, tl.Name)
		}
		return n
	}
	if got := strings.Join(names(token), ","); got != "echo" {
		t.Errorf("filtered list = %q", got)
	}
	if got := strings.Join(names(all), ","); got != "echo,other" {
		t.Errorf("unfiltered list = %q", got)
	}
	r := call(t, url, token, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"other","arguments":{"text":"x"}}}`)
	if r.Error == nil || !strings.Contains(r.Error.Message, "unknown tool") {
		t.Errorf("call of a filtered-out tool: %+v", r)
	}
	r = call(t, url, token, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{"text":"x"}}}`)
	if r.Error != nil || !strings.Contains(string(r.Result), root+":x") {
		t.Errorf("call of an allowed tool: %s %+v", r.Result, r.Error)
	}
}
