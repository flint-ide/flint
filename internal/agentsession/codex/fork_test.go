package codex

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestForkThroughATurn(t *testing.T) {
	h := newHarness(t, "fork.jsonl", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info, err := h.d.Fork(ctx, h.cwd, "thr-old", "turn-2", h.rec.sink)
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != "thr-new" {
		t.Errorf("info = %+v", info)
	}
	log := h.clientLog(t)
	for _, want := range []string{`"method":"thread/fork"`, `"threadId":"thr-old"`, `"lastTurnId":"turn-2"`, `"approvalPolicy":"on-request"`} {
		if !strings.Contains(log, want) {
			t.Errorf("no %s in\n%s", want, log)
		}
	}
}

// An app-server from before lastTurnId copies the whole thread: the chat
// must not open, or it would know what the user went back from.
func TestForkRefusesACopyOfMore(t *testing.T) {
	h := newHarness(t, "fork_whole.jsonl", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := h.d.Fork(ctx, h.cwd, "thr-old", "turn-2", h.rec.sink); !errors.Is(err, errForkPoint) {
		t.Fatalf("err = %v", err)
	}
	if _, err := h.d.Fork(ctx, h.cwd, "thr-old", "", h.rec.sink); err == nil {
		t.Fatal("a fork without a turn should fail")
	}
}
