package workflows

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"flint/internal/runconfig"
)

// The recipe of site/how-to/screenshots-at-the-approval.md is a folder people
// copy: its workflow loads, runs a configuration that is there, and asks for
// the files the script writes; and the page shows the same workflow.
func TestScreenshotsExample(t *testing.T) {
	root := filepath.Join("..", "..", "..", "examples", "workflows", "screenshots")
	list, problems := LoadDir(filepath.Join(root, ".flint", "workflows"), root, SourceProject)
	if len(problems) > 0 || len(list) != 1 || list[0].Name != "screenshots" {
		t.Fatalf("workflows %+v, problems %v", list, problems)
	}
	steps, err := Resolve(list[0], Find(list))
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(steps, func(s Step) bool { return s.Kind == KindScript })
	if i < 0 {
		t.Fatal("no script step")
	}
	step := steps[i]
	configs, err := runconfig.Load(root)
	if err != nil || !slices.ContainsFunc(configs, func(c runconfig.Config) bool { return c.Name == step.Run }) {
		t.Errorf("run %q is not one of %+v (%v)", step.Run, configs, err)
	}
	script, err := os.ReadFile(filepath.Join(root, "scripts", "screenshots.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range step.Artifacts {
		if !strings.Contains(string(script), "file: '"+path+"'") {
			t.Errorf("the script does not write %s", path)
		}
	}
	page, err := os.ReadFile(filepath.Join("..", "..", "..", "site", "how-to", "screenshots-at-the-approval.md"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(filepath.Join(root, ".flint", "workflows", "screenshots.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ReplaceAll(string(page), "\r\n", "\n"), strings.ReplaceAll(string(file), "\r\n", "\n")) {
		t.Error("the page's workflow is not the example's")
	}
}
