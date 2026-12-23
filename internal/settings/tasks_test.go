package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAgentTasksDefaults(t *testing.T) {
	d := Default().AgentTasks
	if d.WorktreeDir != "" || d.BranchPrefix != "agent/" || d.MaxParallel != 3 || d.Sandbox != SandboxDefault || d.SandboxWritable == nil || d.SandboxLocalSockets {
		t.Errorf("defaults = %+v", d)
	}
	if err := Validate(Default()); err != nil {
		t.Fatal(err)
	}
}

func TestCheckAgentTasks(t *testing.T) {
	good := []AgentTasks{
		{},
		{BranchPrefix: "agent/"},
		{BranchPrefix: "me/tasks-"},
		{WorktreeDir: "~/worktrees", BranchPrefix: "x/"},
		{WorktreeDir: "/Volumes/fast/wt"},
		{MaxParallel: 0},
		{MaxParallel: 32},
		{PrepareMinutes: 120},
		{SensitivePaths: []string{"billing/**", "!docs"}},
	}
	for _, a := range good {
		if err := CheckAgentTasks(a); err != nil {
			t.Errorf("%+v: %v", a, err)
		}
	}
	bad := []AgentTasks{
		{WorktreeDir: "relative/dir"},
		{WorktreeDir: "~other/dir"},
		{WorktreeDir: "/tmp/a\nb"},
		{WorktreeDir: "/" + strings.Repeat("a", 1100)},
		{BranchPrefix: "-x/"},
		{BranchPrefix: "/x"},
		{BranchPrefix: "a..b/"},
		{BranchPrefix: "a b/"},
		{BranchPrefix: "a//b"},
		{BranchPrefix: "x.lock/"},
		{BranchPrefix: "a~b"},
		{BranchPrefix: strings.Repeat("a", 41)},
		{MaxParallel: -1},
		{MaxParallel: 33},
		{PrepareMinutes: -1},
		{PrepareMinutes: 121},
		{SensitivePaths: []string{"!"}},
		{SensitivePaths: []string{"../x"}},
		{SensitivePaths: []string{"!!x/" + strings.Repeat("a", 300)}},
		{SensitivePaths: make([]string, MaxSensitivePaths+1)},
	}
	for _, a := range bad {
		if CheckAgentTasks(a) == nil {
			t.Errorf("%+v accepted", a)
		}
	}
}

func TestAgentTasksNormalize(t *testing.T) {
	s, err := decode([]byte(`{"agentTasks":{"worktreeDir":"relative","branchPrefix":"ok/"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.AgentTasks.WorktreeDir != "" || s.AgentTasks.BranchPrefix != "ok/" {
		t.Errorf("normalized = %+v", s.AgentTasks)
	}
	s, _ = decode([]byte(`{"agentTasks":{"branchPrefix":"bad prefix"}}`))
	if s.AgentTasks.BranchPrefix != "agent/" {
		t.Errorf("bad prefix kept: %+v", s.AgentTasks)
	}
	// A file from before the queue keeps its values and gets the default limit;
	// an explicit 0 (no limit) stays, a value out of range is defaulted.
	s, _ = decode([]byte(`{"agentTasks":{"branchPrefix":"ok/"}}`))
	if s.AgentTasks.MaxParallel != 3 || s.AgentTasks.BranchPrefix != "ok/" {
		t.Errorf("old file = %+v", s.AgentTasks)
	}
	s, _ = decode([]byte(`{"agentTasks":{"maxParallel":0}}`))
	if s.AgentTasks.MaxParallel != 0 {
		t.Errorf("no limit = %+v", s.AgentTasks)
	}
	s, _ = decode([]byte(`{"agentTasks":{"maxParallel":500}}`))
	if s.AgentTasks.MaxParallel != 3 {
		t.Errorf("out of range = %+v", s.AgentTasks)
	}
	for raw, want := range map[string]int{`{}`: 10, `{"prepareMinutes":0}`: 10, `{"prepareMinutes":45}`: 45, `{"prepareMinutes":500}`: 10} {
		if s, _ = decode([]byte(`{"agentTasks":` + raw + `}`)); s.AgentTasks.PrepareMinutes != want || s.AgentTasks.PrepareLimit() != want {
			t.Errorf("%s: prepareMinutes = %d, want %d", raw, s.AgentTasks.PrepareMinutes, want)
		}
	}
	// An older file without the key gets the defaults.
	s, _ = decode([]byte(`{"theme":"dark"}`))
	if !reflect.DeepEqual(s.AgentTasks, Default().AgentTasks) {
		t.Errorf("missing key = %+v", s.AgentTasks)
	}
}

func TestAgentTasksSandbox(t *testing.T) {
	tests := []struct {
		json     string
		sandbox  string
		writable []string
	}{
		// a missing value is this installation's default, which the App
		// reads (docs/design/agent-sandbox-defaults.md)
		{`{}`, SandboxDefault, []string{}},
		{`{"agentTasks":{"sandbox":"on"}}`, SandboxOn, []string{}},
		{`{"agentTasks":{"sandbox":"auto"}}`, SandboxAuto, []string{}},
		// a version 1 file wrote "off" on every save: it stays off
		{`{"version":1,"agentTasks":{"sandbox":"off"}}`, SandboxOff, []string{}},
		{`{"agentTasks":{"sandbox":""}}`, SandboxDefault, []string{}},
		// a newer Flint's value asked for confinement: read as on
		{`{"agentTasks":{"sandbox":"strict"}}`, SandboxOn, []string{}},
		{`{"agentTasks":{"sandboxWritable":["~/.cache/go-build","relative","/a/../b","/x","/x"]}}`, SandboxDefault, []string{"~/.cache/go-build", "/x"}},
	}
	for _, tt := range tests {
		s, err := decode([]byte(tt.json))
		if err != nil {
			t.Fatal(err)
		}
		if s.AgentTasks.Sandbox != tt.sandbox || !reflect.DeepEqual(s.AgentTasks.SandboxWritable, tt.writable) {
			t.Errorf("%s: %+v", tt.json, s.AgentTasks)
		}
	}
	if CheckAgentTasks(AgentTasks{Sandbox: "strict"}) == nil {
		t.Error("an unknown sandbox value can be saved")
	}
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	many := make([]string, MaxSandboxWritable+1)
	for i := range many {
		many[i] = "/x"
	}
	for _, c := range []struct {
		list []string
		ok   bool
	}{
		{[]string{"~/cache"}, true},
		{[]string{filepath.Join(home, "cache")}, true},
		{[]string{"~/missing"}, false},
		{[]string{"relative"}, false},
		{[]string{"/a\nb"}, false},
		{many, false},
	} {
		err := CheckSandboxWritable("agentTasks.sandboxWritable", c.list, home)
		if (err == nil) != c.ok {
			t.Errorf("%q: %v", c.list, err)
		}
	}
}

func TestAgentTasksNetwork(t *testing.T) {
	tests := []struct {
		json    string
		network string
		hosts   []string
	}{
		{`{}`, NetworkOpen, []string{}},
		{`{"agentTasks":{"sandboxNetwork":""}}`, NetworkOpen, []string{}},
		{`{"agentTasks":{"sandboxNetwork":"open"}}`, NetworkOpen, []string{}},
		{`{"agentTasks":{"sandboxNetwork":"allowlist"}}`, NetworkAllowlist, []string{}},
		{`{"agentTasks":{"sandboxNetwork":"strict"}}`, NetworkAllowlist, []string{}}, // a newer Flint's: closed
		{`{"agentTasks":{"sandboxAllowedHosts":["Registry.NPMJS.org.","*.example.com:443","1.2.3.4","*.com","x.test:8443","registry.npmjs.org"]}}`,
			NetworkOpen, []string{"registry.npmjs.org", "*.example.com", "x.test:8443"}},
	}
	for _, tt := range tests {
		s, err := decode([]byte(tt.json))
		if err != nil {
			t.Fatal(err)
		}
		if s.AgentTasks.SandboxNetwork != tt.network || !reflect.DeepEqual(s.AgentTasks.SandboxAllowedHosts, tt.hosts) {
			t.Errorf("%s: got %q %v, want %q %v", tt.json, s.AgentTasks.SandboxNetwork, s.AgentTasks.SandboxAllowedHosts, tt.network, tt.hosts)
		}
		if got := s.AgentTasks.Allowlist(); got != (tt.network == NetworkAllowlist) {
			t.Errorf("%s: Allowlist() = %v", tt.json, got)
		}
	}
	if CheckAgentTasks(AgentTasks{SandboxNetwork: "strict"}) == nil {
		t.Error("an unknown sandboxNetwork must be refused on save")
	}
	if err := CheckAgentTasks(AgentTasks{SandboxNetwork: NetworkAllowlist, SandboxAllowedHosts: []string{"a.example.com", "*.b.example.com:8443"}}); err != nil {
		t.Errorf("valid hosts refused: %v", err)
	}
	bad := []string{"", "*", "*.com", "1.2.3.4", "[::1]", "localhost", "bücher.example", "a_b.example", "x.test:0", "x.test:70000", "x.test.1"}
	for _, h := range bad {
		if CheckAgentTasks(AgentTasks{SandboxAllowedHosts: []string{h}}) == nil {
			t.Errorf("host %q must be refused", h)
		}
	}
	if CheckAgentTasks(AgentTasks{SandboxAllowedHosts: make([]string, 51)}) == nil {
		t.Error("more than 50 hosts must be refused")
	}
}

func TestAgentTasksSandboxDefaults(t *testing.T) {
	d := Default().AgentTasks
	if d.Sandbox != SandboxDefault || d.SandboxCaches != CachesSeparate || d.SandboxWorkspaceChats != SandboxOff {
		t.Errorf("defaults = %q %q %q", d.Sandbox, d.SandboxCaches, d.SandboxWorkspaceChats)
	}
	tests := []struct {
		json                       string
		sandbox, caches, workspace string
	}{
		{`{}`, "", "separate", "off"},
		{`{"agentTasks":{"sandbox":"auto","sandboxCaches":"yours","sandboxWorkspaceChats":"on"}}`, "auto", "yours", "on"},
		// unknown values: confinement asked for reads as on, caches as the grant that is smaller
		{`{"agentTasks":{"sandbox":"x","sandboxCaches":"all","sandboxWorkspaceChats":"x"}}`, "on", "separate", "on"},
	}
	for _, tt := range tests {
		s, err := decode([]byte(tt.json))
		if err != nil {
			t.Fatal(err)
		}
		a := s.AgentTasks
		if a.Sandbox != tt.sandbox || a.SandboxCaches != tt.caches || a.SandboxWorkspaceChats != tt.workspace {
			t.Errorf("%s: %+v", tt.json, a)
		}
	}
	for name, a := range map[string]AgentTasks{
		"sandbox":   {Sandbox: "x"},
		"caches":    {SandboxCaches: "all"},
		"workspace": {SandboxWorkspaceChats: "auto"},
	} {
		if CheckAgentTasks(a) == nil {
			t.Errorf("an unknown %s value can be saved", name)
		}
	}
	for _, ok := range []AgentTasks{{Sandbox: "auto"}, {SandboxCaches: "yours"}, {SandboxWorkspaceChats: "on"}} {
		if err := CheckAgentTasks(ok); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
	if !(AgentTasks{SandboxWorkspaceChats: "on"}).WorkspaceConfined() || (AgentTasks{}).WorkspaceConfined() {
		t.Error("WorkspaceConfined")
	}
	if !(AgentTasks{SandboxCaches: "yours"}).YourCaches() || (AgentTasks{}).YourCaches() {
		t.Error("YourCaches")
	}
}

func TestSensitivePathsNormalize(t *testing.T) {
	s, err := decode([]byte(`{"agentTasks":{"sensitivePaths":["billing","/etc","billing","!docs/**",""]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"billing", "!docs/**"}; !reflect.DeepEqual(s.AgentTasks.SensitivePaths, want) {
		t.Errorf("got %q, want %q", s.AgentTasks.SensitivePaths, want)
	}
}

// The part of a pull request's description is on until the user takes it out.
func TestPullRequestEvidenceDefault(t *testing.T) {
	for raw, want := range map[string]bool{`{}`: true, `{"agentTasks":{"branchPrefix":"me/"}}`: true, `{"agentTasks":{"pullRequestEvidence":false}}`: false} {
		s, err := decode([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if s.AgentTasks.PullRequestEvidence != want {
			t.Errorf("%s: %v", raw, s.AgentTasks.PullRequestEvidence)
		}
	}
}
