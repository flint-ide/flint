//go:build !windows

package acpdriver

import (
	"slices"
	"testing"

	as "flint/internal/agentsession"
	"flint/internal/agentsession/confinetest"
)

// A confined chat's custom agent starts through the confiner.
func TestStartConfined(t *testing.T) {
	opts := fakeOpts(t, "")
	d := New(opts)
	t.Cleanup(func() { _ = d.Close() })
	w := confinetest.New(t)
	info, err := d.Start(as.WithEnv(as.WithConfiner(testCtx(t), w.Confiner()), []string{"FLINT_PORT=20010"}), t.TempDir(), func(as.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Stop(info.ID)
	if runs := w.Runs(); len(runs) != 1 || runs[0][1] != opts.Command {
		t.Fatalf("the wrapper ran %q", runs)
	}
	if !slices.Contains(w.Env, "FLINT_PORT=20010") {
		t.Error("the variables of the chat are not in the agent's environment")
	}
}
