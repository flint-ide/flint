package devcontainer_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"flint/internal/devcontainer"
	"flint/internal/devcontainer/devcontainertest"
	"flint/internal/runconfig"
)

const configPath = ".devcontainer.json"

func sample(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, configPath), []byte(`{"image":"x"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func run(t *testing.T, cmd runconfig.Command) string {
	t.Helper()
	out, err := exec.Command(cmd.Program, cmd.Args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %q: %v\n%s", cmd.Program, cmd.Args, err, out)
	}
	return string(out)
}

func TestContainerRunsCommands(t *testing.T) {
	root := sample(t)
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := devcontainertest.New(t, root)
	c := f.Attach(root, configPath)
	if c.Unmapped != "" || !slices.Equal(c.Elevated, []string{"privileged", "capabilities SYS_PTRACE"}) {
		t.Fatalf("container = %+v", c)
	}
	if info, err := os.Stat(c.EnvFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("env file: %v, %v", info, err)
	}
	t.Setenv("HOST_SECRET", "x")
	line := runconfig.Shell(`echo "$PWD|$IN_CONTAINER|$HOST_SECRET|$WHERE|` + root + `/x"`)
	got := run(t, c.Command(line, devcontainer.ExecOptions{Dir: filepath.Join(root, "sub"), Env: []string{"WHERE=" + root}}))
	if want := f.Folder + "/sub|yes||" + f.Folder + "|" + f.Folder + "/x\n"; got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}

	ctx := t.Context()
	if p, err := c.LookPath(ctx, "sh"); err != nil || !filepath.IsAbs(p) {
		t.Errorf("LookPath(sh) = %q, %v", p, err)
	}
	if _, err := c.LookPath(ctx, "no-such-program; echo /bin/sh"); err == nil {
		t.Error("LookPath found nonsense")
	}
	file := filepath.Join(t.TempDir(), "a b", "f")
	if err := c.WriteFile(ctx, file, []byte("data\x00")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	if data, err := c.TakeFile(ctx, file, 100); err != nil || string(data) != "data\x00" {
		t.Errorf("TakeFile = %q, %v", data, err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("TakeFile left the file")
	}
	if line := c.ShellLine(); !strings.HasPrefix(line, "docker exec -it -w ") || !strings.HasSuffix(line, "-u vscode "+devcontainertest.ID[:12]+" sh") {
		t.Errorf("ShellLine = %q", line)
	}

	if err := c.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	d, err := devcontainer.Load(root, configPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Attach(ctx, f.Tools(), c.Started, nil, c.EnvFile); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Errorf("attach to a stopped container = %v", err)
	}
}

// A container that has its own copy of the project must not get paths of
// this computer.
func TestContainerWithoutTheProject(t *testing.T) {
	root := sample(t)
	f := devcontainertest.New(t, root)
	f.Mount("volume")
	if c := f.Attach(root, configPath); !strings.Contains(c.Unmapped, "own copy") {
		t.Errorf("volume: %q", c.Unmapped)
	}
	// A bind mount of another folder: a Docker on another machine.
	f = devcontainertest.New(t, sampleWith(t, `{"image":"other"}`))
	if c := f.Attach(root, configPath); !strings.Contains(c.Unmapped, "is not this folder") {
		t.Errorf("another folder: %q", c.Unmapped)
	}
}

func sampleWith(t *testing.T, config string) string {
	root := sample(t)
	if err := os.WriteFile(filepath.Join(root, configPath), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestSignalFindsDetachedProcesses(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc, which the container (always Linux) has")
	}
	root := sample(t)
	c := devcontainertest.New(t, root).Attach(root, configPath)
	pidFile := filepath.Join(root, "pid")
	cmd := c.Command(runconfig.Shell("sleep 60 & echo $! >pid.new; mv pid.new pid; wait"), devcontainer.ExecOptions{Mark: "a1b2"})
	client := exec.Command(cmd.Program, cmd.Args...)
	if err := client.Start(); err != nil {
		t.Fatal(err)
	}
	var pid []byte
	for i := 0; len(pid) == 0 && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
		pid, _ = os.ReadFile(pidFile)
	}
	running := func() bool {
		stat, err := os.ReadFile("/proc/" + strings.TrimSpace(string(pid)) + "/stat")
		return err == nil && !strings.Contains(string(stat), ") Z ")
	}
	if !running() {
		t.Fatal("nothing started")
	}
	_ = client.Process.Kill()
	_ = client.Wait()
	if err := c.Signal(t.Context(), "ffff", "KILL"); err != nil || !running() {
		t.Fatalf("another mark ended it (%v)", err)
	}
	if err := c.Signal(t.Context(), "a1b2", "KILL"); err != nil {
		t.Fatal(err)
	}
	for i := 0; running(); i++ {
		if i > 500 {
			t.Fatal("still running")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
