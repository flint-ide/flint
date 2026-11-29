package remoteproto

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestInteractive(t *testing.T) {
	for args, want := range map[string]bool{"run approve x": true, "chat allow c r": true, "run list": false, "chat show c": false, "run": false} {
		if got := Interactive(strings.Fields(args)); got != want {
			t.Errorf("Interactive(%q) = %v", args, got)
		}
	}
}

// Every command of the list has a shape, and the shapes are what the
// desktop sends and nothing more.
func TestAllowedShapes(t *testing.T) {
	for _, c := range Commands {
		if _, ok := shapes[c]; !ok {
			t.Errorf("%q has no shape", c)
		}
	}
	if len(shapes) != len(Commands) {
		t.Errorf("%d shapes for %d commands", len(shapes), len(Commands))
	}
	for _, ok := range []string{
		"run list --json", "run show abc --json", "run log abc step-1 --attempt 2 --json", "run log abc step-1 --attempt=2 --json",
		"workflow run gate --agent claude --json", "run send-back abc --step review --json", "chat show abc --after 0 --json",
		"chat allow abc toolu_01 ", "task new --json", "chat send abc",
	} {
		if err := Allowed(strings.Fields(ok)); err != nil {
			t.Errorf("Allowed(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{
		"workflow run gate --repos /etc --json", "chat list --all", "task list --all --json", "run list --folder /etc",
		"chat list --folder=/etc", "task new --base main", "workflow show gate --agent x", "run show", "run show a b",
		"run show -x", "run show abc --json --json", "run show abc --json=1", "chat show abc --after x", "chat show abc --after",
		"run log abc ../x", "workflow run ../x", "workflow run gate --agent ../x", "run continue abc", "help", "chat send abc --text hi",
		"run show abc -- --json",
	} {
		if err := Allowed(strings.Fields(bad)); !errors.Is(err, ErrNotAvailable) {
			t.Errorf("Allowed(%q) = %v", bad, err)
		}
	}
}

func TestAllowedFilesAndOwner(t *testing.T) {
	if err := AllowedFiles([]string{"workflow", "run", "x"}, map[string]string{"task": "t"}); err != nil {
		t.Error(err)
	}
	if err := AllowedFiles([]string{"workflow", "run", "x"}, map[string]string{"repos": "/etc"}); err == nil {
		t.Error("a file of an option the desktop never sends")
	}
	if err := AllowedFiles([]string{"run", "list"}, map[string]string{"task": "t"}); err == nil {
		t.Error("a file for a command that takes none")
	}
	for args, want := range map[string]string{
		"run show r1 --json": "run r1", "run log r1 s --json": "run r1", "task stop t1": "task t1", "chat allow c1 q1": "chat c1",
		"chat send c1": "chat c1", "run list --json": " ", "workflow run gate": " ", "task new": " ",
	} {
		kind, id := Owner(strings.Fields(args))
		if got := kind + " " + id; got != want {
			t.Errorf("Owner(%q) = %q, want %q", args, got, want)
		}
	}
	// Every command that takes a run, task or chat id is checked.
	for _, c := range Commands {
		sh := shapes[c]
		if len(sh.args) > 0 && sh.args[0] == wordID && sh.owner == "" {
			t.Errorf("%q takes an id but names no owner", c)
		}
		if slices.Contains([]string{"run", "task", "chat"}, sh.owner) != (sh.owner != "") {
			t.Errorf("%q: owner %q", c, sh.owner)
		}
	}
}
