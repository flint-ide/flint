package localhistory

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/cli"
	"flint/internal/settings"
)

func TestCommands(t *testing.T) {
	f := newFixture(t, true)
	f.commit("a.txt", "b.txt")
	f.write("a.txt", "agent wrote this\n")
	if err := os.Remove(f.path("b.txt")); err != nil {
		t.Fatal(err)
	}
	f.outside("a.txt", "b.txt")
	run := func(path string, args ...string) (cli.Result, error) {
		t.Helper()
		for _, c := range f.api.commands() {
			if c.Path == path {
				return c.Run(context.Background(), cli.NewCall(f.root, args, nil))
			}
		}
		t.Fatalf("no command %s", path)
		return cli.Result{}, nil
	}
	res, err := run("file history", "a.txt")
	if err != nil || !strings.Contains(res.Text, "Outside Flint") || !strings.Contains(res.Text, "Last commit") {
		t.Fatalf("history = %q, %v", res.Text, err)
	}
	first := res.JSON.(FileVersions).Versions[1].ID
	if res, err = run("file show", "a.txt", first); err != nil || res.Text != "a.txt committed\n" {
		t.Errorf("show = %q, %v", res.Text, err)
	}
	if _, err = run("file restore", "a.txt", first); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(f.path("a.txt")); string(data) != "a.txt committed\n" {
		t.Errorf("restored %q", data)
	}
	f.r.batch(context.Background())
	f.want("a.txt", "You: restored=a.txt committed", "Outside Flint=agent wrote this", "Last commit=a.txt committed")

	if res, err = run("file deleted"); err != nil || !strings.Contains(res.Text, "b.txt") {
		t.Fatalf("deleted = %q, %v", res.Text, err)
	}
	if _, err = run("file restore", "b.txt", res.JSON.([]DeletedFile)[0].Version); err != nil {
		t.Error(err)
	}
	for name, args := range map[string][]string{
		"unknown version": {"a.txt", "ffffffff"},
		"outside":         {"../x", first},
		"another file":    {"b.txt", first},
	} {
		if _, err := run("file restore", args...); err == nil {
			t.Errorf("%s: restored", name)
		}
	}
	if _, err := run("file clear"); err != nil {
		t.Fatal(err)
	}
	if res, _ := run("file history", "a.txt"); !strings.Contains(res.Text, "No versions") {
		t.Errorf("after clear: %q", res.Text)
	}
}

// A folder swapped for a link after the deletion leads nowhere outside.
func TestRestoreStaysInTheFolder(t *testing.T) {
	f := newFixture(t, false)
	f.write("dir/a.txt", "a")
	f.outside("dir/a.txt")
	if err := os.RemoveAll(f.path("dir")); err != nil {
		t.Fatal(err)
	}
	f.outside("dir")
	v, _ := f.r.store.Versions(f.path("dir/a.txt"))
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, f.path("dir")); err != nil {
		t.Skip(err)
	}
	if err := f.api.RestoreDeleted(f.path("dir/a.txt"), v[len(v)-1].ID); err == nil {
		t.Error("restored through a link")
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "a.txt")); err == nil {
		t.Error("a file was written outside the folder")
	}
}

func TestAgentRestoreNeedsATrustedFolder(t *testing.T) {
	f := newFixture(t, false)
	call := cli.NewCall(f.root, []string{"a.txt", "1"}, nil)
	f.host.SetUntrusted(f.root)
	if err := f.api.agentRestore(context.Background(), call); err == nil || !strings.Contains(err.Error(), "Restricted Mode") {
		t.Errorf("untrusted: %v", err)
	}
	f.host.SetTrusted(f.root)
	if err := f.api.agentRestore(context.Background(), call); err != nil {
		t.Errorf("trusted: %v", err)
	}
}

func TestSettings(t *testing.T) {
	def := Section.Get(settings.Default())
	if err := check(def); err != nil || !def.Enabled {
		t.Errorf("defaults %+v: %v", def, err)
	}
	bad := def
	bad.Days, bad.MaxFileKB = 0, 1<<30
	if err := check(bad); err == nil || !strings.Contains(err.Error(), "localHistory.days") || !strings.Contains(err.Error(), "maxFileKB") {
		t.Errorf("check = %v", err)
	}
	if got := normalize(bad); got != def {
		t.Errorf("normalize = %+v", got)
	}
}
