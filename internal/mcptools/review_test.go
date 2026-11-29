package mcptools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"flint/internal/git"
)

func TestReviewTools(t *testing.T) {
	refused := errors.New("not a task's worktree")
	tools := ReviewTools(func(context.Context, string) (git.ReviewRepo, error) { return git.ReviewRepo{}, refused })
	if len(tools) != len(ReviewNames) {
		t.Fatalf("%d tools, want %d", len(tools), len(ReviewNames))
	}
	for i, tool := range tools {
		if tool.Name != ReviewNames[i] || tool.Acts {
			t.Errorf("tool %d = %s (acts %v)", i, tool.Name, tool.Acts)
		}
		var schema map[string]any
		if err := json.Unmarshal(tool.InputSchema, &schema); err != nil || schema["additionalProperties"] != false {
			t.Errorf("%s: schema %s: %v", tool.Name, tool.InputSchema, err)
		}
		// The locator decides before anything runs.
		if _, err := tool.Call(context.Background(), "/wt", json.RawMessage(`{}`)); !errors.Is(err, refused) {
			t.Errorf("%s: %v, want the locator's refusal", tool.Name, err)
		}
	}
}

func TestStrictDecode(t *testing.T) {
	var a struct {
		Rev string `json:"rev"`
	}
	for in, ok := range map[string]bool{``: true, `null`: true, `{"rev":"HEAD"}`: true, `{"rev":"HEAD","x":1}`: false, `{} {}`: false, `[1]`: false} {
		if err := strictDecode(json.RawMessage(in), &a); (err == nil) != ok {
			t.Errorf("strictDecode(%q) = %v", in, err)
		}
	}
	if err := strictDecode(json.RawMessage(`{"rev":1}`), &a); err == nil || !strings.Contains(err.Error(), "invalid arguments") {
		t.Errorf("wrong type: %v", err)
	}
}
