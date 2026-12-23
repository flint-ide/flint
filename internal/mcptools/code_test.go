package mcptools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"flint/internal/codenav"
	"flint/internal/mcpserver"
)

// fakeCoder records what it was asked.
type fakeCoder struct {
	asked string
	err   error
}

func (f *fakeCoder) Ask(_ context.Context, root, query, symbol, file string, limit int) (codenav.Answer, error) {
	f.asked = fmt.Sprint(root, " ", query, " ", symbol, " ", file, " ", limit)
	return codenav.Answer{Query: query, Total: 1, Places: []codenav.Place{{Path: "a.go", Line: 3, Name: "run", Text: "stop()"}}}, f.err
}

func (f *fakeCoder) FindPath(_ context.Context, root, from, to string) (codenav.Path, error) {
	f.asked = root + " " + from + " " + to
	return codenav.Path{From: codenav.Step{Name: from}, To: codenav.Step{Name: to}, Functions: 2, Notes: []string{"No proof."}}, f.err
}

func TestCodeTools(t *testing.T) {
	s := NewSources()
	if tools := s.Tools(Config{Code: true}); len(tools) != 0 {
		t.Errorf("offered with nobody to answer: %+v", tools)
	}
	f := &fakeCoder{}
	s.Code = f
	if tools := s.Tools(Config{}); len(tools) != 0 {
		t.Errorf("offered while switched off: %+v", tools)
	}
	for _, name := range CodeNames {
		if tool := toolNamed(t, s, allOn, name); tool.Acts || tool.Timeout <= 0 || tool.Timeout > mcpserver.MaxCallTimeout {
			t.Errorf("%s: acts %v, timeout %v", name, tool.Acts, tool.Timeout)
		}
	}
	out, err := run(t, s, ToolQueryCode, "/p", `{"query":"usages","symbol":"stop","file":"b.go","limit":5}`)
	if err != nil || out != "usages: 1\na.go:3  run  stop()" || f.asked != "/p usages stop b.go 5" {
		t.Errorf("query_code = %q, %v (asked %q)", out, err, f.asked)
	}
	out, err = run(t, s, ToolCallPath, "/p", `{"from":"main","to":"stop"}`)
	if err != nil || out != "No chain of calls found from main to stop (2 functions looked at).\nNo proof." || f.asked != "/p main stop" {
		t.Errorf("find_call_path = %q, %v (asked %q)", out, err, f.asked)
	}
	for failure, want := range map[error]string{
		fmt.Errorf("asking: %w", context.DeadlineExceeded): "may still be loading",
		errors.New("2 symbols are called stop"):            "2 symbols are called stop",
	} {
		f.err = failure
		if _, err := run(t, s, ToolQueryCode, "/p", `{}`); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
	if _, err := run(t, s, ToolCallPath, "/p", `{"from":1}`); err == nil || !strings.Contains(err.Error(), "invalid arguments") {
		t.Errorf("err = %v", err)
	}
}
