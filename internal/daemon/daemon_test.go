package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	root := t.TempDir()
	a, b, dash := filepath.Join(root, "a"), filepath.Join(root, "b"), filepath.Join(root, "--trust")
	for _, d := range []string{a, b, dash} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var many []string
	for i := range MaxFolders + 1 {
		d := filepath.Join(root, fmt.Sprintf("m%d", i))
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		many = append(many, d)
	}

	for _, tc := range []struct {
		name string
		args []string
		want Options
		err  string
	}{
		{name: "one folder", args: []string{a}, want: Options{Folders: []string{a}}},
		{name: "flags in any order", args: []string{a, "--trust", b, "--no-console", "--allow-detached"},
			want: Options{Folders: []string{a, b}, Trust: true, NoConsole: true, AllowDetached: true}},
		{name: "allow desktop", args: []string{"--allow-desktop", a, "--trust"}, want: Options{Folders: []string{a}, Trust: true, AllowDesktop: true}},
		{name: "relative to cwd", args: []string{"a", "./b/"}, want: Options{Folders: []string{a, b}}},
		{name: "after --", args: []string{"--trust", "--", "--trust"}, want: Options{Folders: []string{dash}, Trust: true}},
		{name: "help", args: []string{"--help"}, want: Options{Help: true}},
		{name: "help with a bad folder", args: []string{"-h", "nope"}, err: "no such folder"},
		{name: "no folder", args: []string{"--trust"}, err: "which folder"},
		{name: "nothing", args: nil, err: "which folder"},
		{name: "missing", args: []string{filepath.Join(root, "nope")}, err: "no such folder"},
		{name: "a file", args: []string{file}, err: "is not a folder"},
		{name: "twice", args: []string{a, "a"}, err: "named twice"},
		{name: "too many", args: many, err: "at most 16 folders"},
		{name: "unknown flag", args: []string{"--yes", a}, err: `unknown flag "--yes"`},
		{name: "empty", args: []string{""}, err: "empty folder"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.args, root)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("Parse(%q) error = %v, want %q", tc.args, err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse(%q): %v", tc.args, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Parse(%q) = %+v, want %+v", tc.args, got, tc.want)
			}
		})
	}
}

func TestParseRelativeWithoutCwd(t *testing.T) {
	if _, err := Parse([]string{"a"}, ""); err == nil {
		t.Fatal("a relative folder without a working directory was accepted")
	}
}

func TestUsageNamesAllowDesktop(t *testing.T) {
	for _, want := range []string{"--allow-desktop", "ssh", "sandboxed"} {
		if !strings.Contains(Usage, want) {
			t.Errorf("the usage does not mention %q", want)
		}
	}
}
