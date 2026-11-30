package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"flint/internal/config"
	"flint/internal/extensions/sandbox"
	"flint/internal/mcpserver"
	"flint/internal/settings"
)

func TestSandboxMode(t *testing.T) {
	full := sandbox.Support{Available: true, SocketFilter: true}
	noSeccomp := sandbox.Support{Available: true}
	none := sandbox.Support{Reason: "this kernel has no Landlock"}
	tests := []struct {
		name             string
		value, def, goos string
		s                sandbox.Support
		on               bool
		whyHas           string
	}{
		{"on", "on", "", "linux", none, true, ""},
		{"on on macOS", "on", "off", "darwin", full, true, ""},
		{"an unknown value reads as on", "strict", "off", "linux", none, true, ""},
		{"off", "off", "auto", "linux", full, false, ""},
		{"auto on Linux with seccomp", "auto", "", "linux", full, true, ""},
		{"auto without seccomp", "auto", "", "linux", noSeccomp, false, "no seccomp socket filter"},
		{"auto without Landlock", "auto", "", "linux", none, false, "no Landlock"},
		{"auto on macOS", "auto", "", "darwin", full, false, "Keychain"},
		{"auto on Windows", "auto", "", "windows", none, false, "no sandbox for Windows"},
		{"auto elsewhere", "auto", "", "freebsd", none, false, "no Landlock"},
		{"the default of a new installation", "", "auto", "linux", full, true, ""},
		{"the default of a new installation without seccomp", "", "auto", "linux", noSeccomp, false, "no seccomp socket filter"},
		{"the default of a new installation on macOS", "", "auto", "darwin", full, false, "Keychain"},
		{"the default of an existing installation", "", "off", "linux", full, false, ""},
		{"no marker counts as off", "", "", "linux", full, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			on, why := sandboxMode(tt.value, tt.def, tt.goos, tt.s)
			if on != tt.on || !strings.Contains(why, tt.whyHas) || (tt.whyHas == "" && why != "") {
				t.Errorf("= %v, %q", on, why)
			}
		})
	}
}

func TestSandboxInstallDefault(t *testing.T) {
	tests := []struct {
		name                          string
		stateExisted, settingsExisted bool
		def, notice                   string
	}{
		{"a new installation", false, false, "auto", ""},
		{"state.json only", true, false, "off", "pending"},
		{"settings.json only", false, true, "off", "pending"},
		{"both", true, true, "off", "pending"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &App{configDir: t.TempDir()}
			if err := a.recordSandboxDefault(tt.stateExisted, tt.settingsExisted); err != nil {
				t.Fatal(err)
			}
			var st appState
			if err := config.LoadJSON(a.statePath(), &st); err != nil {
				t.Fatal(err)
			}
			if st.AgentSandboxDefault != tt.def || st.AgentSandboxNotice != tt.notice {
				t.Errorf("state = %q %q, want %q %q", st.AgentSandboxDefault, st.AgentSandboxNotice, tt.def, tt.notice)
			}
			// Recorded once: a later start, with both files there, keeps it
			// (a deleted settings.json keeps the installation's default).
			if err := a.recordSandboxDefault(true, true); err != nil {
				t.Fatal(err)
			}
			if a.state.AgentSandboxDefault != tt.def || a.state.AgentSandboxNotice != tt.notice {
				t.Errorf("changed on a later start: %+v", a.state)
			}
		})
	}
}

// A new installation (the default "auto") confines a task's agent with no
// setting saved where the system has what it needs; without seccomp it does
// not, and Settings says why.
func TestAgentSandboxByDefault(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("auto is on for Linux only")
	}
	f := newSandboxFixture(t)
	f.app.settings.AgentTasks.Sandbox = settings.SandboxDefault
	f.app.state.AgentSandboxDefault = settings.SandboxAuto
	sandboxGOOS = "linux"
	t.Cleanup(func() { sandboxGOOS = runtime.GOOS })
	probeSandbox = func() sandbox.Support {
		return sandbox.Support{Available: true, SocketFilter: true, Mechanism: "Test sandbox"}
	}
	info, err := f.open(f.task.Worktree)
	if err != nil || info.Sandbox == nil {
		t.Fatalf("a new installation's task chat: %+v %v", info.Sandbox, err)
	}
	api := &SettingsAPI{app: f.app}
	if s := api.AgentSandboxSupport(); !s.TasksOn || !s.DefaultOn || s.DefaultReason != "" {
		t.Errorf("support = %+v", s)
	}
	// An existing installation keeps off.
	f.app.state.AgentSandboxDefault = settings.SandboxOff
	if info, err := f.open(f.task.Worktree); err != nil || info.Sandbox != nil {
		t.Errorf("an existing installation: %+v %v", info.Sandbox, err)
	}
	if s := api.AgentSandboxSupport(); s.TasksOn || s.DefaultOn || s.DefaultReason != "" {
		t.Errorf("existing support = %+v", s)
	}
	// Without the socket filter the default stays off and says why.
	f.app.state.AgentSandboxDefault = settings.SandboxAuto
	probeSandbox = func() sandbox.Support { return sandbox.Support{Available: true, Mechanism: "Test sandbox"} }
	before := f.drv.count()
	info, err = f.open(f.task.Worktree)
	if err != nil || info.Sandbox != nil || f.drv.count() != before+1 {
		t.Errorf("without seccomp: %+v %v", info.Sandbox, err)
	}
	if s := api.AgentSandboxSupport(); s.TasksOn || s.DefaultOn || !strings.Contains(s.DefaultReason, "seccomp") {
		t.Errorf("support without seccomp = %+v", s)
	}
	// An explicit "on" is not "auto": it confines (or refuses) anyway.
	f.app.settings.AgentTasks.Sandbox = settings.SandboxOn
	if info, err := f.open(f.task.Worktree); err != nil || info.Sandbox == nil {
		t.Errorf("on: %+v %v", info.Sandbox, err)
	}
}

func TestAgentSandboxNotice(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("auto is on for Linux only")
	}
	tests := []struct {
		name     string
		notice   string
		sandbox  string
		seccomp  bool
		shown    bool
		turnOn   bool
		wantMode string
	}{
		{"pending, off, supported", "pending", "", true, true, true, "on"},
		{"declined", "pending", "", true, true, false, ""},
		{"an explicit off still gets the offer", "pending", "off", true, true, false, "off"},
		{"already answered", "done", "", true, false, false, ""},
		{"never pending (a new installation)", "", "", true, false, false, ""},
		{"already on", "pending", "on", true, false, false, "on"},
		{"not supported here", "pending", "", false, false, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSandboxFixture(t)
			sandboxGOOS = "linux"
			t.Cleanup(func() { sandboxGOOS = runtime.GOOS })
			probeSandbox = func() sandbox.Support {
				return sandbox.Support{Available: true, SocketFilter: tt.seccomp, Mechanism: "Test sandbox"}
			}
			f.app.settings.AgentTasks.Sandbox = tt.sandbox
			f.app.state.AgentSandboxDefault, f.app.state.AgentSandboxNotice = settings.SandboxOff, tt.notice
			api := &SettingsAPI{app: f.app}
			if got := api.AgentSandboxNotice(); got != tt.shown {
				t.Fatalf("shown = %v, want %v", got, tt.shown)
			}
			if !tt.shown {
				return
			}
			if err := api.AnswerAgentSandboxNotice(tt.turnOn); err != nil {
				t.Fatal(err)
			}
			if api.AgentSandboxNotice() {
				t.Error("shown again after the answer")
			}
			if got := f.app.currentSettings().AgentTasks.Sandbox; got != tt.wantMode {
				t.Errorf("saved sandbox = %q, want %q", got, tt.wantMode)
			}
			var st appState
			if err := config.LoadJSON(f.app.statePath(), &st); err != nil || st.AgentSandboxNotice != "done" {
				t.Errorf("state = %+v %v", st, err)
			}
		})
	}
}

func TestWithoutGitSigning(t *testing.T) {
	tests := []struct {
		name string
		env  []string
		want []string
	}{
		{"none", []string{"A=1"}, []string{"A=1", "GIT_CONFIG_KEY_0=commit.gpgSign", "GIT_CONFIG_VALUE_0=false", "GIT_CONFIG_KEY_1=tag.gpgSign", "GIT_CONFIG_VALUE_1=false", "GIT_CONFIG_COUNT=2"}},
		{"after an existing count", []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.x", "GIT_CONFIG_VALUE_0=y"},
			[]string{"GIT_CONFIG_KEY_0=core.x", "GIT_CONFIG_VALUE_0=y", "GIT_CONFIG_KEY_1=commit.gpgSign", "GIT_CONFIG_VALUE_1=false", "GIT_CONFIG_KEY_2=tag.gpgSign", "GIT_CONFIG_VALUE_2=false", "GIT_CONFIG_COUNT=3"}},
		{"a bad count", []string{"GIT_CONFIG_COUNT=x"}, []string{"GIT_CONFIG_KEY_0=commit.gpgSign", "GIT_CONFIG_VALUE_0=false", "GIT_CONFIG_KEY_1=tag.gpgSign", "GIT_CONFIG_VALUE_1=false", "GIT_CONFIG_COUNT=2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := withoutGitSigning(tt.env)
			slices.Sort(got)
			want := slices.Clone(tt.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("got  %q\nwant %q", got, want)
			}
		})
	}
}

// A task chat's build caches are folders of Flint's own, granted one by one,
// with the variables pointing the tools there; "yours" grants the user's own
// list and sets no variable. Commits are not signed.
func TestAgentSandboxBuildCaches(t *testing.T) {
	f := newSandboxFixture(t)
	root, _ := agentCacheRoot()
	if _, err := f.open(f.task.Worktree); err != nil {
		t.Fatal(err)
	}
	got := f.drv.last()
	spec := f.launched(t)
	caches := filepath.Join(root, "agent-caches")
	for _, c := range sandbox.SeparateCaches(caches) {
		if v, _ := envValue(got, c.Var); v != c.Path {
			t.Errorf("%s = %q, want %q", c.Var, v, c.Path)
		}
		if !isDir(c.Path) {
			t.Errorf("%s was not made", c.Path)
		}
		if !strings.Contains(spec, c.Path) && runtime.GOOS == "linux" {
			t.Errorf("the launch does not grant %s", c.Path)
		}
	}
	if runtime.GOOS == "linux" && slices.Contains(linuxWrites(t, spec), caches) {
		t.Error("the folder of caches itself is granted")
	}
	if v, _ := envValue(got, "GIT_CONFIG_COUNT"); v != "2" {
		t.Errorf("GIT_CONFIG_COUNT = %q", v)
	}
	// "Your own caches".
	own := filepath.Join(f.home, ".cache", "go-build")
	if err := os.MkdirAll(own, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("GOCACHE", "")
	f.app.settings.AgentTasks.SandboxCaches = settings.CachesYours
	info, err := f.open(f.task.Worktree)
	if err != nil {
		t.Fatal(err)
	}
	got = f.drv.last()
	if _, ok := envValue(got, "GOCACHE"); ok {
		t.Error("yours: GOCACHE is set")
	}
	if runtime.GOOS == "linux" {
		if !slices.Contains(linuxWrites(t, f.launched(t)), own) {
			t.Error("yours: the Go build cache is not granted")
		}
	}
	if info.Sandbox.Caches != settings.CachesYours {
		t.Errorf("view caches = %q", info.Sandbox.Caches)
	}
}

func TestAgentSandboxCachesListsOnlyCaches(t *testing.T) {
	f := newSandboxFixture(t)
	for _, v := range []string{"GOCACHE", "GOMODCACHE", "GOPATH", "npm_config_cache", "npm_config_store_dir", "YARN_CACHE_FOLDER", "PIP_CACHE_DIR", "CARGO_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
		t.Setenv(v, "")
	}
	// Go's default build cache is under os.UserCacheDir: ~/Library/Caches on
	// macOS, ~/.cache elsewhere.
	cacheDir := ".cache"
	if runtime.GOOS == "darwin" {
		cacheDir = "Library/Caches"
	}
	if err := os.MkdirAll(filepath.Join(f.home, cacheDir, "go-build"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A hostile environment: a cache variable pointing at credentials.
	t.Setenv("PIP_CACHE_DIR", filepath.Join(f.home, ".ssh"))
	if err := os.MkdirAll(filepath.Join(f.home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	views := (&SettingsAPI{app: f.app}).AgentSandboxCaches()
	states := map[string]CacheView{}
	for _, v := range views {
		states[v.Tool] = v
	}
	if v := states["go-build"]; v.State != "granted" || v.Path != "~/"+cacheDir+"/go-build" {
		t.Errorf("go-build = %+v", v)
	}
	if v := states["yarn"]; v.State != "missing" {
		t.Errorf("yarn = %+v", v)
	}
	if v := states["pip"]; v.State != "refused" || v.Reason == "" {
		t.Errorf("pip pointing at ~/.ssh = %+v", v)
	}
	for _, v := range views {
		if strings.Contains(v.Path, ".cargo") && !strings.HasSuffix(v.Path, "registry") && !strings.HasSuffix(v.Path, "git") {
			t.Errorf("%+v is not a cache folder", v)
		}
	}
}

// workspaceFixture is a sandbox fixture with the workspace setting on; its
// repository's top is the workspace folder.
func workspaceFixture(t *testing.T) *sandboxFixture {
	t.Helper()
	if runtime.GOOS == "darwin" {
		t.Skip("workspace chats are refused on macOS until a hard link into .git is checked there")
	}
	f := newSandboxFixture(t)
	f.app.settings.AgentTasks.SandboxWorkspaceChats = settings.SandboxOn
	ro := probeReadOnly
	probeReadOnly = func() (bool, string) { return true, "" }
	t.Cleanup(func() { probeReadOnly = ro })
	return f
}

func TestWorkspaceChatStartsConfined(t *testing.T) {
	f := workspaceFixture(t)
	info, err := f.open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	spec := f.launched(t)
	if info.Sandbox == nil || !info.Sandbox.GitReadOnly || info.Sandbox.Caches != settings.CachesSeparate || info.Sandbox.UnsignedCommits {
		t.Fatalf("view = %+v", info.Sandbox)
	}
	if !slices.Contains(info.Sandbox.Writes, "the worktree") {
		t.Errorf("Writes = %q", info.Sandbox.Writes)
	}
	repo := realPath(f.repo)
	if runtime.GOOS == "linux" {
		if !strings.Contains(spec, `"readOnly":["`+filepath.Join(repo, ".git")+`"]`) {
			t.Errorf(".git is not read-only:\n%s", spec)
		}
		written := linuxWrites(t, spec)
		if !slices.Contains(written, repo) {
			t.Errorf("the folder is not writable: %q", written)
		}
		for _, closed := range []string{filepath.Join(f.home, ".ssh"), filepath.Join(f.home, ".agent"), filepath.Join(f.home, ".claude"), f.app.configDir} {
			if slices.Contains(written, closed) {
				t.Errorf("%s is writable", closed)
			}
		}
		for _, w := range written {
			if strings.HasSuffix(w, ".git") || strings.Contains(w, ".git/") {
				t.Errorf("git is writable: %s", w)
			}
		}
	}
	// The engine's private folder: agent-homes/<hash>/<engine>, only that.
	private := f.privateHome(t)
	root, _ := agentCacheRoot()
	if filepath.Dir(filepath.Dir(private)) != filepath.Join(root, "agent-homes") || filepath.Base(private) != "agent" {
		t.Errorf("private folder %s", private)
	}
	if got, _ := envValue(f.drv.last(), "GIT_CONFIG_COUNT"); got != "" {
		t.Errorf("a workspace chat has git settings: %q", got)
	}
	// Flint's own runs there.
	if !f.app.untrustedAgentRun(f.repo) {
		t.Error("headless agents load the project's settings in a confined workspace")
	}
	if err := f.app.approveAction(mcpserver.WithCaller(context.Background(), info.ID), mcpserver.Approval{Root: f.repo, Tool: "run_tests"}); !errors.Is(err, errSandboxedAction) {
		t.Errorf("acting tool of a confined chat: %v", err)
	}
	// Dropped with the chat.
	f.app.forgetChat(info.ID)
	if _, _, ok := f.app.chatSandboxes.folders.containing(repo); ok {
		t.Error("the folder stays confined after its last chat")
	}
}

func TestWorkspaceChatRefusals(t *testing.T) {
	f := workspaceFixture(t)
	plain := t.TempDir()
	linked := t.TempDir()
	if err := os.Symlink(f.repo, filepath.Join(linked, ".git")); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(f.repo, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"no git": plain, ".git a link": linked, "a subfolder of a repository": sub} {
		t.Run(name, func(t *testing.T) {
			before := f.drv.count()
			_, err := f.open(dir)
			if err == nil || !strings.Contains(err.Error(), agentSandboxWorkspaceOff) {
				t.Fatalf("err = %v", err)
			}
			if f.drv.count() != before {
				t.Error("an agent started")
			}
		})
	}
	for name, commondir := range map[string]string{"a git folder inside": "", "a common dir inside": "common"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			inner := filepath.Join(dir, ".repo")
			target := inner
			if commondir != "" {
				// gitdir outside, commondir back inside the folder
				target = t.TempDir()
				if err := os.WriteFile(filepath.Join(target, "commondir"), []byte(inner+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(inner, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+target+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			before := f.drv.count()
			_, err := f.open(dir)
			if err == nil || !strings.Contains(err.Error(), "lies inside") || !strings.Contains(err.Error(), agentSandboxWorkspaceOff) {
				t.Fatalf("err = %v", err)
			}
			if f.drv.count() != before {
				t.Error("an agent started")
			}
		})
	}
	t.Run("a .git file (a linked worktree) starts", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+filepath.Join(f.repo, ".git")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if info, err := f.open(dir); err != nil || info.Sandbox == nil {
			t.Errorf("%+v %v", info.Sandbox, err)
		}
	})
}

func TestWorkspaceChatFailsClosed(t *testing.T) {
	tests := []struct {
		name  string
		setup func()
		want  string
	}{
		{"no sandbox", func() {
			probeSandbox = func() sandbox.Support { return sandbox.Support{Reason: "this kernel has no Landlock"} }
		}, "the sandbox is not available here (this kernel has no Landlock)"},
		{"no read-only mounts", func() {
			probeReadOnly = func() (bool, string) { return false, "unprivileged user namespaces are not allowed" }
		}, "cannot keep .git read-only here (unprivileged user namespaces are not allowed)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if runtime.GOOS != "linux" && tt.name == "no read-only mounts" {
				t.Skip("macOS denies .git in the profile")
			}
			f := workspaceFixture(t)
			tt.setup()
			_, err := f.open(f.repo)
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), agentSandboxWorkspaceOff) {
				t.Fatalf("err = %v", err)
			}
			_, err = f.app.resumeChatWith(context.Background(), f.app.loadDefinedAgents(), "conf", f.repo, "s9", "")
			if err == nil || f.drv.count() != 0 {
				t.Errorf("resume: %v, %d started", err, f.drv.count())
			}
		})
	}
}

func TestWorkspaceSettingOffConfinesNothing(t *testing.T) {
	f := workspaceFixture(t)
	f.app.settings.AgentTasks.SandboxWorkspaceChats = settings.SandboxOff
	info, err := f.open(f.repo)
	if err != nil || info.Sandbox != nil {
		t.Fatalf("%+v %v", info.Sandbox, err)
	}
	if f.app.untrustedAgentRun(f.repo) {
		t.Error("a trusted, unconfined folder's headless agents ignore project settings")
	}
	// A task's worktree still gets the task sandbox, not the workspace one.
	f.app.settings.AgentTasks.SandboxWorkspaceChats = settings.SandboxOn
	info, err = f.open(f.task.Worktree)
	if err != nil || info.Sandbox == nil || info.Sandbox.GitReadOnly || !info.Sandbox.UnsignedCommits {
		t.Errorf("task chat: %+v %v", info.Sandbox, err)
	}
}

// The network allowlist applies to a workspace chat as to a task chat.
func TestWorkspaceChatAllowlist(t *testing.T) {
	f := allowlistFixture(t)
	f.app.settings.AgentTasks.SandboxWorkspaceChats = settings.SandboxOn
	ro := probeReadOnly
	probeReadOnly = func() (bool, string) { return true, "" }
	t.Cleanup(func() { probeReadOnly = ro })
	info, err := f.open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if info.Sandbox == nil || info.Sandbox.Network != settings.NetworkAllowlist || !info.Sandbox.GitReadOnly {
		t.Fatalf("view = %+v", info.Sandbox)
	}
	if v, _ := envValue(f.drv.last(), "HTTPS_PROXY"); !strings.HasPrefix(v, "http://127.0.0.1:") {
		t.Error("no proxy for the workspace chat")
	}
	// Refused as for tasks, naming the way out of the workspace chat.
	f.app.settings.AgentTasks.SandboxLocalSockets = true
	before := f.drv.count()
	_, err = f.open(f.repo)
	if err == nil || !strings.Contains(err.Error(), "cannot be combined with “Allow local sockets”") || !strings.Contains(err.Error(), agentSandboxWorkspaceOff) || f.drv.count() != before {
		t.Errorf("err = %v", err)
	}
}

// Flint's git in a confined workspace folder runs no hooks while a confined
// chat runs there (a hook may run a script the agent can edit), and refuses a
// repository planted in a subfolder.
func TestWorkspaceGit(t *testing.T) {
	f := workspaceFixture(t)
	repo := realPath(f.repo)
	info, err := f.open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if !f.app.gitUntrusted(repo) || !f.app.gitUntrusted(filepath.Join(repo, "pkg")) {
		t.Error("git runs hooks in a confined workspace folder")
	}
	f.app.forgetChat(info.ID)
	if f.app.gitUntrusted(repo) {
		t.Error("the folder stays untrusted after its last chat")
	}
	if _, err := f.open(f.repo); err != nil {
		t.Fatal(err)
	}
	planted := filepath.Join(repo, "sub", "deeper")
	if err := os.MkdirAll(filepath.Join(planted, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := f.app.gitGuard(planted, nil); err == nil || !strings.Contains(err.Error(), "the agent made a repository in "+planted) {
		t.Errorf("planted repository: %v", err)
	}
	if err := f.app.gitGuard(filepath.Join(repo, "sub"), nil); err != nil {
		t.Errorf("a folder above it: %v", err)
	}
	if err := f.app.gitGuard(repo, nil); err != nil {
		t.Errorf("the folder's own repository: %v", err)
	}
}

// The planted-repository guard holds after the chat ended and after a
// restart, while the setting is on, and not once it is off.
func TestWorkspaceGitGuardOutlivesChat(t *testing.T) {
	f := workspaceFixture(t)
	repo := realPath(f.repo)
	info, err := f.open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	planted := filepath.Join(repo, "sub", "deeper")
	if err := os.MkdirAll(filepath.Join(planted, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.app.forgetChat(info.ID)
	if _, _, ok := f.app.chatSandboxes.folders.containing(repo); ok {
		t.Fatal("the folder is still confined")
	}
	check := func(when string) {
		t.Helper()
		if err := f.app.gitGuard(planted, nil); err == nil || !strings.Contains(err.Error(), "the agent made a repository in "+planted) {
			t.Errorf("%s: planted repository: %v", when, err)
		}
		if err := f.app.gitGuard(filepath.Join(repo, "sub"), nil); err != nil {
			t.Errorf("%s: a folder above it: %v", when, err)
		}
		if err := f.app.gitGuard(repo, nil); err != nil {
			t.Errorf("%s: the folder's own repository: %v", when, err)
		}
	}
	check("after the chat")
	// A restart: nothing is remembered of any chat.
	f.app.chatSandboxes.folders = confinedFolders{}
	check("after a restart")
	f.app.settings.AgentTasks.SandboxWorkspaceChats = settings.SandboxOff
	if err := f.app.gitGuard(planted, nil); err != nil {
		t.Errorf("setting off: %v", err)
	}
}

// A workspace folder that is, holds or links into a configuration place
// (a version-controlled ~/.claude, ~/.config/nvim, a dotfiles repository
// whose files ~/.zshrc links to) is refused: the agent would write what runs
// outside the sandbox.
func TestWorkspaceChatRefusesConfigurationFolders(t *testing.T) {
	f := workspaceFixture(t)
	repoIn := func(dir string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	dots := repoIn(filepath.Join(f.home, "dotfiles"))
	if err := os.WriteFile(filepath.Join(dots, "zshrc"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dots, "zshrc"), filepath.Join(f.home, ".zshrc")); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(f.home, ".config")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(f.home, "code-nvim")
	if err := os.Symlink(repoIn(filepath.Join(cfg, "nvim")), linked); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{
		"~/.claude under git":      repoIn(filepath.Join(f.home, ".claude")),
		"~/.config/fish under git": repoIn(filepath.Join(cfg, "fish")),
		"a link to ~/.config/nvim": linked,
		"~/.codex under git":       repoIn(filepath.Join(f.home, ".codex")),
	} {
		t.Run(name, func(t *testing.T) {
			before := f.drv.count()
			_, err := f.open(dir)
			if err == nil || !strings.Contains(err.Error(), "configuration that runs outside the sandbox") || !strings.Contains(err.Error(), agentSandboxWorkspaceOff) {
				t.Fatalf("err = %v", err)
			}
			if f.drv.count() != before {
				t.Error("an agent started")
			}
		})
	}
	// A repository that a configuration place links into (~/.zshrc -> dotfiles/zshrc)
	// is not caught by name alone: it is the place that resolves into it.
	t.Run("a repository a configuration file links into", func(t *testing.T) {
		before := f.drv.count()
		_, err := f.open(dots)
		if err == nil || !strings.Contains(err.Error(), "configuration that runs outside the sandbox") {
			t.Fatalf("err = %v", err)
		}
		if f.drv.count() != before {
			t.Error("an agent started")
		}
	})
}

// On macOS confined workspace chats are refused, so Settings does not offer
// them and says why.
func TestAgentSandboxSupportWorkspaceDarwin(t *testing.T) {
	f := newSandboxFixture(t)
	sandboxGOOS = "darwin"
	t.Cleanup(func() { sandboxGOOS = runtime.GOOS })
	probeSandbox = func() sandbox.Support { return sandbox.Support{Available: true, Mechanism: "Test sandbox"} }
	s := (&SettingsAPI{app: f.app}).AgentSandboxSupport()
	if s.Workspace || !strings.Contains(s.WorkspaceReason, "macOS") {
		t.Errorf("support = %+v", s)
	}
}
