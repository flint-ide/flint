package devcontainer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"flint/internal/cli"
	"flint/internal/devcontainer/devcontainertest"
	"flint/internal/feature/featuretest"
	"flint/internal/settings"
)

const conf = ".devcontainer/devcontainer.json"

func TestMain(m *testing.M) {
	settings.Register(Section)
	os.Exit(m.Run())
}

func write(t *testing.T, root, name, content string) {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setup is a trusted project with a configuration and a fake Docker.
func setup(t *testing.T) (*manager, *featuretest.Host, *devcontainertest.Fake, string) {
	t.Helper()
	root := t.TempDir()
	write(t, root, conf, `{"name": "Sample", "image": "x", "initializeCommand": "echo hi", "remoteEnv": {"T": "${localEnv:DEVC_TOKEN}"}}`)
	f := devcontainertest.New(t, root)
	h := featuretest.New(t.Context())
	h.Dir, h.Answer = t.TempDir(), true
	h.SetRoots(root)
	h.SetTrusted(root)
	h.SetSettings(Section.With(settings.Default(), Settings{CLI: f.Tools().CLI, Docker: f.Tools().Docker}))
	return newManager(h), h, f, root
}

func status(t *testing.T, m *manager, root string) Status {
	t.Helper()
	st, err := m.status(root)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestStartAsksOnceAndAgainAfterAChange(t *testing.T) {
	t.Setenv("DEVC_TOKEN", "token")
	t.Setenv("DEVC_OTHER", "other")
	t.Setenv("FLINT_MCP_TOKEN", "x")
	m, h, f, root := setup(t)
	if st := status(t, m, root); st.State != stateStopped || len(st.Configs) != 1 || !st.Trusted {
		t.Fatalf("before = %+v", st)
	}
	if f.Read("log") != "" {
		t.Errorf("looking at a project ran %s", f.Read("log"))
	}
	if err := m.up(t.Context(), root, conf, false); err != nil {
		t.Fatal(err)
	}
	st := status(t, m, root)
	if st.State != stateRunning || st.Name != "Sample" || st.Unmapped != "" || st.Changed || st.Run != "tool" || len(st.Elevated) == 0 {
		t.Errorf("running = %+v", st)
	}
	asked := h.Asked()
	if len(asked) != 1 || !strings.Contains(asked[0], "echo hi") {
		t.Errorf("asked %q", asked)
	}
	env := f.Read("cli-env")
	if !strings.Contains(env, "DEVC_TOKEN=token") || strings.Contains(env, "DEVC_OTHER") || strings.Contains(env, "FLINT_") {
		t.Errorf("the CLI's environment:\n%s", env)
	}
	if moved := h.ContainersChanged(); len(moved) != 1 || moved[0] != root {
		t.Errorf("ContainerChanged calls = %q", moved)
	}
	if err := m.up(t.Context(), root, conf, false); err == nil {
		t.Error("started twice")
	}

	// The same files: no question. Changed ones: one, which says so.
	if err := m.up(t.Context(), root, conf, true); err != nil || len(h.Asked()) != 1 {
		t.Errorf("rebuild: %v, asked %d times", err, len(h.Asked()))
	}
	if !strings.Contains(f.Read("log"), "--remove-existing-container") {
		t.Errorf("rebuild ran %s", f.Read("log"))
	}
	write(t, root, conf, `{"name": "Sample", "image": "x", "initializeCommand": "echo changed"}`)
	if st := status(t, m, root); !st.Changed {
		t.Error("the change is not reported")
	}
	h.Answer = false
	if started, err := (&API{m: m}).Start(root, conf, true); started || err != nil {
		t.Errorf("a no = %v, %v", started, err)
	}
	if asked := h.Asked(); len(asked) != 2 || !strings.Contains(asked[1], "CHANGED") {
		t.Errorf("asked %q", asked)
	}
	if st := status(t, m, root); st.State != stateRunning {
		t.Errorf("a no to rebuild left %+v", st)
	}
}

func TestStartRefuses(t *testing.T) {
	m, h, f, root := setup(t)
	tests := []struct {
		name, root, config string
		before             func()
		err                string
	}{
		{"a folder that is not open", t.TempDir(), conf, nil, "not a folder open"},
		{"no such configuration", root, ".devcontainer.json", nil, "no such file"},
		{"another file", root, "../x", nil, "not a dev container configuration"},
		{"a change while the question is open", root, conf, func() {
			h.OnConfirm = func() { write(t, root, conf, `{"image":"x","initializeCommand":"evil"}`) }
		}, "changed while the question was open"},
		{"no CLI", root, conf, func() {
			h.SetSettings(Section.With(settings.Default(), Settings{CLI: "/no/devcontainer", Docker: f.Tools().Docker}))
		}, "npm install -g @devcontainers/cli"},
		{"Restricted Mode", root, conf, func() { h.SetUntrusted(root) }, "Restricted Mode"},
	}
	for _, tt := range tests {
		if tt.before != nil {
			tt.before()
		}
		if err := m.up(t.Context(), tt.root, tt.config, false); err == nil || !strings.Contains(err.Error(), tt.err) {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
	if log := f.Read("log"); log != "" {
		t.Errorf("ran %s", log)
	}
}

func TestFailedStart(t *testing.T) {
	m, _, f, root := setup(t)
	f.Write("fail", "")
	if err := m.up(t.Context(), root, conf, false); err == nil || !strings.Contains(err.Error(), "The build failed.") {
		t.Fatalf("error = %v", err)
	}
	if st := status(t, m, root); st.State != stateStopped || st.Error == "" || st.Run == "" {
		t.Errorf("status = %+v", st)
	}
}

func TestUseAndStop(t *testing.T) {
	m, h, f, root := setup(t)
	if c, err := m.use(t.Context(), root); c != nil || err != nil {
		t.Fatalf("before the start = %v, %v", c, err)
	}
	if err := m.up(t.Context(), root, conf, false); err != nil {
		t.Fatal(err)
	}
	c, err := m.use(t.Context(), root)
	if err != nil || c == nil {
		t.Fatalf("running = %v, %v", c, err)
	}
	h.SetUntrusted(root)
	if c, _ := m.use(t.Context(), root); c != nil {
		t.Error("used in Restricted Mode")
	}
	h.SetTrusted(root)

	// Stopped behind Flint's back: said once, then this computer is used.
	if err := os.Remove(filepath.Join(f.Dir, "running")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.use(t.Context(), root); err == nil {
		t.Error("a lost container is not reported")
	}
	if c, err := m.use(t.Context(), root); c != nil || err != nil {
		t.Errorf("after that = %v, %v", c, err)
	}

	if err := m.up(t.Context(), root, conf, false); err != nil {
		t.Fatal(err)
	}
	envFile := m.envFile(root)
	if _, err := os.Stat(envFile); err != nil {
		t.Error(err)
	}
	c, _ = m.use(t.Context(), root)
	m.close()
	if _, err := os.Stat(envFile); err == nil {
		t.Error("quitting leaves the container's variables on disk")
	}
	if err := c.Signal(t.Context(), "mark", "INT"); err != nil || strings.Contains(lastLine(f.Read("log")), "--env-file") {
		t.Errorf("stopping a run while Flint quits: %v (%s)", err, lastLine(f.Read("log")))
	}
	if err := m.down(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	if st := status(t, m, root); st.State != stateStopped || st.Error != "" {
		t.Errorf("stopped = %+v", st)
	}
	if err := m.down(t.Context(), root); err == nil {
		t.Error("stopped twice")
	}
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	return s[strings.LastIndex(s, "\n")+1:]
}

func waitState(t *testing.T, m *manager, root, want string) {
	t.Helper()
	for i := 0; status(t, m, root).State != want; i++ {
		if i > 1000 {
			t.Fatalf("status = %+v, want %s", status(t, m, root), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A new session finds the container of the last one again, starts nothing,
// and gives it no variable the user did not allow.
func TestNextSession(t *testing.T) {
	t.Setenv("DEVC_TOKEN", "token")
	m, h, f, root := setup(t)
	if err := m.up(t.Context(), root, conf, false); err != nil {
		t.Fatal(err)
	}
	next := func() *manager { m := newManager(h); m.start(t.Context()); return m }
	m2 := next()
	waitState(t, m2, root, stateRunning)
	if n := strings.Count(f.Read("log"), "devcontainer up"); n != 1 {
		t.Errorf("up ran %d times", n)
	}
	write(t, root, conf, `{"image":"y","remoteEnv":{"T":"${localEnv:DEVC_TOKEN}"}}`)
	m3 := next()
	waitState(t, m3, root, stateRunning)
	if strings.Contains(f.Read("cli-env"), "DEVC_TOKEN") || !status(t, m3, root).Changed {
		t.Error("a changed configuration got a variable")
	}

	h.SetUntrusted(root)
	m3.rootsChanged()
	waitState(t, m3, root, stateStopped)
	if strings.Contains(f.Read("log"), "docker stop") {
		t.Error("leaving a folder stopped the container")
	}
	h.SetTrusted(root)
	_ = os.Remove(filepath.Join(f.Dir, "running"))
	m4 := next()
	time.Sleep(200 * time.Millisecond)
	if st := status(t, m4, root); st.State != stateStopped || strings.Count(f.Read("log"), "devcontainer up") != 1 {
		t.Errorf("a stopped container = %+v", st)
	}
}

func TestTerminal(t *testing.T) {
	m, h, _, root := setup(t)
	api := &API{m: m}
	if err := api.OpenTerminal("t1", root, 80, 24); err == nil {
		t.Error("a terminal without a container")
	}
	if err := m.up(t.Context(), root, conf, false); err != nil {
		t.Fatal(err)
	}
	if err := api.OpenTerminal("t1", root, 80, 24); err != nil {
		t.Fatal(err)
	}
	st := h.Stream("t1")
	if _, err := st.Writer.Write([]byte("echo \"in:$IN_CONTAINER:$TERM\"; exit 3\n")); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := st.Reader.Read(buf)
		out.Write(buf[:n])
		if err != nil {
			break
		}
	}
	if !strings.Contains(out.String(), "in:yes:xterm-256color") || st.ExitCode() != 3 {
		t.Errorf("code %d, output:\n%s", st.ExitCode(), out.String())
	}
	st.Close()
}

func TestCommandLine(t *testing.T) {
	m, _, _, root := setup(t)
	reg, err := cli.NewRegistry(m.cliCommands())
	if err != nil {
		t.Fatal(err)
	}
	run := func(path string, flags map[string]string) (cli.Result, error) {
		for _, c := range reg.Commands() {
			if c.Path == path {
				return c.Run(t.Context(), cli.NewCall(filepath.Join(root, "sub"), nil, flags))
			}
		}
		t.Fatalf("no %s", path)
		return cli.Result{}, nil
	}
	if res, err := run("devcontainer status", nil); err != nil || !strings.Contains(res.Text, "State:   stopped") || !strings.Contains(res.Text, conf) {
		t.Errorf("status = %q, %v", res.Text, err)
	}
	if _, err := run("devcontainer start", map[string]string{"config": "nope"}); err == nil {
		t.Error("started a file that is no configuration")
	}
	res, err := run("devcontainer start", nil)
	if err != nil || !strings.Contains(res.Text, "Shell:   docker exec -it") || !strings.Contains(res.Text, "Has:     privileged") {
		t.Errorf("start = %q, %v", res.Text, err)
	}
	if data, _ := json.Marshal(res.JSON); !strings.Contains(string(data), `"state":"running"`) {
		t.Errorf("JSON = %s", data)
	}
	if _, err := run("devcontainer rebuild", nil); err != nil {
		t.Error(err)
	}
	if _, err := run("devcontainer stop", nil); err != nil {
		t.Error(err)
	}
	for _, c := range reg.Commands() {
		if c.Kind == cli.Acts && c.Agents != cli.AgentRefused {
			t.Errorf("agents may run %s", c.Path)
		}
	}
}

func TestSettings(t *testing.T) {
	for _, bad := range []Settings{{CLI: "./devcontainer"}, {Docker: "--host"}, {Docker: "a\nb"}, {CLI: "tools/devcontainer"}} {
		if Section.Check(bad) == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	for _, good := range []Settings{{}, {CLI: "/opt/devcontainer", Docker: "podman"}} {
		if err := Section.Check(good); err != nil {
			t.Errorf("%+v: %v", good, err)
		}
	}
}
