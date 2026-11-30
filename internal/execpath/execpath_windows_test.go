//go:build windows

package execpath

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindWindowsPathext(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "agent.cmd"), "@echo off\r\n", 0o644)
	write(t, filepath.Join(dir, "agent.ps1"), "x", 0o644)
	write(t, filepath.Join(dir, "other.exe"), "MZ", 0o644)
	write(t, filepath.Join(dir, "other.cmd"), "@echo off\r\n", 0o644)
	if p, err := find("windows", "agent", dir, ".COM;.EXE;.BAT;.CMD", nil); err != nil || p != filepath.Join(dir, "agent.cmd") {
		t.Errorf("agent: %q, %v", p, err)
	}
	if _, err := find("windows", "agent.ps1", dir, "", nil); err == nil {
		t.Error("a .ps1 was found as a program")
	}
	if p, _ := find("windows", "other", dir, ".CMD;.EXE", nil); p != filepath.Join(dir, "other.cmd") {
		t.Errorf("PATHEXT order not followed: %q", p)
	}
	if p, _ := find("windows", "other", dir, "", nil); p != filepath.Join(dir, "other.exe") {
		t.Errorf("default PATHEXT order: %q", p)
	}
	if p, err := find("windows", filepath.Join(dir, "other"), "", "", nil); err != nil || p != filepath.Join(dir, "other.exe") {
		t.Errorf("explicit path without extension: %q, %v", p, err)
	}
	if p, err := find("windows", "agent", "relative;"+dir, "", nil); err != nil || p != filepath.Join(dir, "agent.cmd") {
		t.Errorf("relative entry: %q, %v", p, err)
	}
}

func run(t *testing.T, l Launch) string {
	t.Helper()
	out, err := l.Command(context.Background(), nil).CombinedOutput()
	if err != nil {
		t.Fatalf("%+v: %v: %s", l, err, out)
	}
	return string(out)
}

func TestNpmShimRunsUnderNodeWithArgumentsIntact(t *testing.T) {
	node, err := exec.LookPath("node.exe")
	if err != nil {
		t.Skip("node.exe is not installed")
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, "node_modules", "@x", "tool", "cli.js"), "console.log(JSON.stringify(process.argv.slice(2)))\n", 0o644)
	shim := filepath.Join(dir, "tool.cmd")
	write(t, shim, shimLine(`node_modules\@x\tool\cli.js`), 0o644)
	args := []string{`say "hi"`, "a&b", "%PATH%", `{"k":"v w"}`, `trailing\`}
	l, err := Resolve(shim, args)
	if err != nil {
		t.Fatal(err)
	}
	if l.CmdLine != "" || !strings.EqualFold(filepath.Base(l.Path), "node.exe") {
		t.Fatalf("not unwrapped: %+v (node %s)", l, node)
	}
	want := `["say \"hi\"","a&b","%PATH%","{\"k\":\"v w\"}","trailing\\"]`
	if got := strings.TrimSpace(run(t, l)); got != want {
		t.Errorf("arguments = %s, want %s", got, want)
	}
}

func TestPlainCmdThroughCmdExe(t *testing.T) {
	dir := t.TempDir()
	bat := filepath.Join(dir, "echo args.cmd")
	write(t, bat, "@echo off\r\necho [%~1] [%~2]\r\n", 0o644)
	l, err := Resolve(bat, []string{"plain", "with space"})
	if err != nil || l.CmdLine == "" {
		t.Fatalf("%+v, %v", l, err)
	}
	if got := strings.TrimSpace(run(t, l)); got != "[plain] [with space]" {
		t.Errorf("output = %q", got)
	}
	if _, err := Resolve(bat, []string{"a&b", `"`}); err == nil {
		t.Error("an argument with a quote was accepted")
	}
}

func TestSameEnvKeyOnWindows(t *testing.T) {
	if !SameEnvKey("Path", "PATH") {
		t.Error("environment names are case-insensitive on Windows")
	}
}

// A .cmd started in an untrusted project that calls a bare `node` must not
// run a node.bat planted in that project (its working directory).
func TestCmdLaunchIgnoresProgramInWorkingDirectory(t *testing.T) {
	project := t.TempDir()
	write(t, filepath.Join(project, "node.bat"), "@echo DECOY\r\n", 0o644)
	write(t, filepath.Join(project, "node.cmd"), "@echo DECOY\r\n", 0o644)
	bin := t.TempDir()
	write(t, filepath.Join(bin, "node.bat"), "@echo FROM-PATH\r\n", 0o644)
	agent := filepath.Join(t.TempDir(), "agent.cmd")
	write(t, agent, "@echo off\r\nnode\r\n", 0o644)
	l, err := Resolve(agent, nil)
	if err != nil || !l.ViaCmd() {
		t.Fatalf("%+v, %v", l, err)
	}
	root := os.Getenv("SystemRoot")
	env := []string{"PATH=" + bin + ";" + root + `\System32`, "PATHEXT=.COM;.EXE;.BAT;.CMD", "SystemRoot=" + root}
	cmd := l.Command(context.Background(), env)
	cmd.Dir = project
	out, _ := cmd.CombinedOutput()
	if strings.Contains(string(out), "DECOY") || !strings.Contains(string(out), "FROM-PATH") {
		t.Errorf("output = %q, want the PATH node, not the project's", out)
	}
}
