package cli

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
)

// A remote session's caller runs commands that act like a person in a
// terminal: a human decision goes to env.Confirm, names the remote caller and
// runs only after a yes with an unchanged key; the agent path is never taken;
// a remote caller that is also an agent, detached or unknown is refused.
func TestRemoteCaller(t *testing.T) {
	remote := Caller{Remote: true, PID: 7, Program: "flint", What: "Flint's desktop app on another computer, over ssh"}
	for _, yes := range []bool{false, true} {
		var key atomic.Value
		key.Store("r1/2/1")
		var ran atomic.Int32
		reg := humanRegistry(t, &key, &ran)
		var shown []Question
		env := Env{
			Who:     func() Caller { return remote },
			Confirm: func(_ context.Context, q Question) bool { shown = append(shown, q); return yes },
			ConfirmAgent: func(context.Context, AgentRequest) error {
				t.Error("the agent path was taken for a remote caller")
				return nil
			},
		}
		resp := DispatchWith(t.Context(), reg, Request{Args: []string{"run", "approve", "r1"}}, env)
		if len(shown) != 1 || !strings.Contains(shown[0].Message, "Asked by Flint's desktop app on another computer, over ssh.") ||
			strings.Contains(shown[0].Message, "command line (pid") {
			t.Fatalf("dialog %+v", shown)
		}
		switch {
		case yes && (resp.Exit != 0 || ran.Load() != 1):
			t.Errorf("after yes: %+v ran %d", resp, ran.Load())
		case !yes && (resp.Exit != ExitFailed || ran.Load() != 0 || !strings.Contains(resp.Stderr, NotApproved)):
			t.Errorf("after no: %+v ran %d", resp, ran.Load())
		}
	}
	// The key changes while the dialog is open: nothing runs.
	var key atomic.Value
	key.Store("r1/2/1")
	var ran atomic.Int32
	reg := humanRegistry(t, &key, &ran)
	env := Env{
		Who:     func() Caller { return remote },
		Confirm: func(context.Context, Question) bool { key.Store("r1/3/1"); return true },
	}
	if resp := DispatchWith(t.Context(), reg, Request{Args: []string{"run", "approve", "r1"}}, env); resp.Exit != ExitFailed || ran.Load() != 0 {
		t.Errorf("changed key: %+v ran %d", resp, ran.Load())
	}
	// A remote caller must be a plain one.
	for _, c := range []Caller{
		{Remote: true, Agent: true, What: "claude"}, {Remote: true, Detached: true, What: "x"}, {Remote: true, Unknown: true, What: "x"},
	} {
		reg := humanRegistry(t, &key, &ran)
		env := Env{Who: func() Caller { return c }, Confirm: func(context.Context, Question) bool { t.Error("asked"); return true }}
		if resp := DispatchWith(t.Context(), reg, Request{Args: []string{"run", "approve", "r1"}}, env); resp.Exit != ExitFailed {
			t.Errorf("%+v: %+v", c, resp)
		}
	}
}
