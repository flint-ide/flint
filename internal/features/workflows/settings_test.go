package workflows

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"flint/internal/feature"
	"flint/internal/settings"
)

// base is a valid section with only the given fields changed.
func base(change func(s *Settings)) Settings {
	s := defaultSettings()
	if change != nil {
		change(&s)
	}
	return s
}

func TestSettings(t *testing.T) {
	cases := []struct {
		in      Settings
		norm    Settings
		invalid bool
	}{
		{base(nil), base(nil), false},
		{base(func(s *Settings) { s.MaxAttempts, s.FallbackAgent, s.ResumeAfterMinutes = 1, "codex", 720 }),
			base(func(s *Settings) { s.MaxAttempts, s.FallbackAgent, s.ResumeAfterMinutes = 1, "codex", 720 }), false},
		{base(func(s *Settings) { s.MaxAttempts = 0 }), base(nil), true},
		{base(func(s *Settings) { s.MaxAttempts = 11 }), base(nil), true},
		{base(func(s *Settings) { s.MaxAttempts, s.FallbackAgent = 2, "Codex CLI" }), base(func(s *Settings) { s.MaxAttempts = 2 }), true},
		{base(func(s *Settings) { s.MaxAttempts, s.ResumeAfterMinutes = 2, -1 }), base(func(s *Settings) { s.MaxAttempts = 2 }), true},
		{base(func(s *Settings) { s.MaxAttempts, s.ResumeAfterMinutes = 2, 721 }), base(func(s *Settings) { s.MaxAttempts = 2 }), true},
		{base(func(s *Settings) { s.Sandbox, s.SandboxNetwork = SandboxOn, NetworkOn }), base(func(s *Settings) { s.Sandbox, s.SandboxNetwork = SandboxOn, NetworkOn }), false},
		// sandboxNetwork: off, loopback (the default) or on; anything else is off, and refused when saved.
		{base(func(s *Settings) { s.SandboxNetwork = NetworkOff }), base(func(s *Settings) { s.SandboxNetwork = NetworkOff }), false},
		{base(func(s *Settings) { s.SandboxNetwork = "everything" }), base(func(s *Settings) { s.SandboxNetwork = NetworkOff }), true},
		{base(func(s *Settings) { s.SandboxNetwork = "" }), base(func(s *Settings) { s.SandboxNetwork = NetworkOff }), true},
		{base(func(s *Settings) { s.SandboxLocalSockets, s.SandboxTerminals = true, true }), base(func(s *Settings) { s.SandboxLocalSockets, s.SandboxTerminals = true, true }), false},
		// On is the default: an unknown or missing value is on, an explicit off stays off.
		{base(func(s *Settings) { s.Sandbox = SandboxOff }), base(func(s *Settings) { s.Sandbox = SandboxOff }), false},
		{base(func(s *Settings) { s.Sandbox, s.SandboxNetwork = SandboxOff, NetworkOn }), base(func(s *Settings) { s.Sandbox, s.SandboxNetwork = SandboxOff, NetworkOn }), false},
		{base(func(s *Settings) { s.Sandbox = "docker" }), base(nil), true},
		{base(func(s *Settings) { s.Sandbox = "OFF" }), base(nil), true},
		{base(func(s *Settings) { s.Sandbox = "" }), base(nil), true},
		{base(func(s *Settings) { s.Nudges = 0 }), base(func(s *Settings) { s.Nudges = 0 }), false},
		{base(func(s *Settings) { s.Nudges = 5 }), base(func(s *Settings) { s.Nudges = 5 }), false},
		{base(func(s *Settings) { s.Nudges = 6 }), base(nil), true},
		{base(func(s *Settings) { s.Nudges = -1 }), base(nil), true},
		// artifactMaxKiB: 1 to 16384; 0 (a file from before the key) is the default.
		{base(func(s *Settings) { s.ArtifactMaxKiB = 64 }), base(func(s *Settings) { s.ArtifactMaxKiB = 64 }), false},
		{base(func(s *Settings) { s.ArtifactMaxKiB = 16384 }), base(func(s *Settings) { s.ArtifactMaxKiB = 16384 }), false},
		{base(func(s *Settings) { s.ArtifactMaxKiB = 0 }), base(nil), true},
		{base(func(s *Settings) { s.ArtifactMaxKiB = 16385 }), base(nil), true},
		// reviewerAsks: off by default, kept when on.
		{base(func(s *Settings) { s.ReviewerAsks = true }), base(func(s *Settings) { s.ReviewerAsks = true }), false},
		// codexReview: refused ("") by default, "allow" kept, anything else refused.
		{base(func(s *Settings) { s.CodexReview = CodexReviewAllow }), base(func(s *Settings) { s.CodexReview = CodexReviewAllow }), false},
		{base(func(s *Settings) { s.CodexReview = "yes" }), base(nil), true},
		{base(func(s *Settings) { s.CodexReview = "Allow" }), base(nil), true},
		// Nil lists (an old file, JSON null) become empty ones.
		{base(func(s *Settings) { s.SandboxWritable, s.Schedules, s.WaitingCommand = nil, nil, nil }), base(nil), false},
		// waitingCommand: empty by default; a program (a bare name or an
		// absolute path) and its arguments, kept as written; a command that
		// breaks a rule is dropped whole, never run in part.
		{base(func(s *Settings) { s.WaitingCommand = []string{"notify", "--topic", "two words", "$(x)"} }),
			base(func(s *Settings) { s.WaitingCommand = []string{"notify", "--topic", "two words", "$(x)"} }), false},
		{base(func(s *Settings) { s.WaitingCommand = []string{"/usr/local/bin/notify"} }), base(func(s *Settings) { s.WaitingCommand = []string{"/usr/local/bin/notify"} }), false},
		{base(func(s *Settings) { s.WaitingCommand = []string{"./notify"} }), base(nil), true},
		{base(func(s *Settings) { s.WaitingCommand = []string{"bin/notify", "x"} }), base(nil), true},
		{base(func(s *Settings) { s.WaitingCommand = []string{"-c", "x"} }), base(nil), true},
		{base(func(s *Settings) { s.WaitingCommand = []string{""} }), base(nil), true},
		{base(func(s *Settings) { s.WaitingCommand = []string{"notify", ""} }), base(nil), true},
		{base(func(s *Settings) { s.WaitingCommand = []string{"notify", "a\nb"} }), base(nil), true},
		{base(func(s *Settings) { s.WaitingCommand = []string{"notify", "a\x00b"} }), base(nil), true},
		{base(func(s *Settings) { s.WaitingCommand = []string{"notify", strings.Repeat("x", maxWaitingArg+1)} }), base(nil), true},
		{base(func(s *Settings) { s.WaitingCommand = slices.Repeat([]string{"notify"}, maxWaitingCommand+1) }), base(nil), true},
		{base(func(s *Settings) { s.WaitingCommand = slices.Repeat([]string{"notify"}, maxWaitingCommand) }),
			base(func(s *Settings) { s.WaitingCommand = slices.Repeat([]string{"notify"}, maxWaitingCommand) }), false},
	}
	for _, c := range cases {
		if got := normalizeSettings(c.in); !reflect.DeepEqual(got, c.norm) {
			t.Errorf("normalize(%+v) = %+v, want %+v", c.in, got, c.norm)
		}
		if err := checkSettings(c.in); (err != nil) != c.invalid {
			t.Errorf("check(%+v) = %v", c.in, err)
		}
	}
	if d := Section.Default(); !reflect.DeepEqual(d, Settings{MaxAttempts: 3, Nudges: 2, ResumeInterrupted: true, Sandbox: "on", SandboxNetwork: "loopback", SandboxWritable: []string{}, Schedules: []Schedule{}, ArtifactMaxKiB: 1024, UseStepModels: true, WaitingCommand: []string{}}) {
		t.Errorf("default %+v", d)
	}
}

func TestSettingsMissingKeysKeepDefaults(t *testing.T) {
	settings.Register(Section)
	var s settings.Settings
	if err := json.Unmarshal([]byte(`{"workflows": {"fallbackAgent": "codex"}}`), &s); err != nil {
		t.Fatal(err)
	}
	want := base(func(s *Settings) { s.FallbackAgent = "codex" })
	if got := Section.Get(settings.Normalize(s)); !reflect.DeepEqual(got, want) {
		t.Errorf("decoded %+v", got)
	}
}

func TestSettingsSandboxFromFile(t *testing.T) {
	settings.Register(Section)
	cases := []struct{ json, want string }{
		{`{}`, SandboxOn},
		{`{"workflows": {}}`, SandboxOn},
		{`{"workflows": {"sandbox": "on"}}`, SandboxOn},
		{`{"workflows": {"sandbox": "off"}}`, SandboxOff},
		{`{"workflows": {"sandbox": "nonsense"}}`, SandboxOn},
		{`{"workflows": {"sandbox": ""}}`, SandboxOn},
	}
	for _, c := range cases {
		var s settings.Settings
		if err := json.Unmarshal([]byte(c.json), &s); err != nil {
			t.Fatal(err)
		}
		if got := Section.Get(settings.Normalize(s)).Sandbox; got != c.want {
			t.Errorf("%s: sandbox %q, want %q", c.json, got, c.want)
		}
	}
}

// resumeInterrupted is on by default and when the key is missing; false
// turns it off. A value of another type leaves the section unreadable, as
// for the other booleans: the defaults apply.
func TestSettingsResumeInterruptedFromFile(t *testing.T) {
	settings.Register(Section)
	cases := []struct {
		json string
		want bool
	}{
		{`{}`, true},
		{`{"workflows": {}}`, true},
		{`{"workflows": {"maxAttempts": 2}}`, true},
		{`{"workflows": {"resumeInterrupted": true}}`, true},
		{`{"workflows": {"resumeInterrupted": false}}`, false},
		{`{"workflows": {"resumeInterrupted": null}}`, true},
	}
	for _, c := range cases {
		var s settings.Settings
		if err := json.Unmarshal([]byte(c.json), &s); err != nil {
			t.Fatal(err)
		}
		if got := Section.Get(settings.Normalize(s)).ResumeInterrupted; got != c.want {
			t.Errorf("%s: resumeInterrupted %v, want %v", c.json, got, c.want)
		}
	}
	for _, raw := range []string{`{"resumeInterrupted": "no"}`, `{"resumeInterrupted": 0}`} {
		s := defaultSettings()
		if err := json.Unmarshal([]byte(raw), &s); err == nil {
			t.Errorf("%s read without an error", raw)
		}
	}
}

func TestSandboxWritable(t *testing.T) {
	home := t.TempDir()
	cache := filepath.Join(home, "cache")
	if err := os.Mkdir(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	many := make([]string, maxWritable+1)
	for i := range many {
		many[i] = fmt.Sprintf("/cache%d", i)
	}
	cases := []struct {
		list []string
		// kept is what loading keeps; err a part of the save's refusal ("" saves).
		kept []string
		err  string
	}{
		{[]string{cache, "~/cache"}, []string{cache, "~/cache"}, ""},
		{[]string{"relative/cache"}, []string{}, "not an absolute, clean path"},
		{[]string{cache + "/../cache"}, []string{}, "not an absolute, clean path"},
		{[]string{"~/a/../cache"}, []string{}, "not an absolute, clean path"},
		{[]string{"~/"}, []string{}, "not an absolute, clean path"},
		{[]string{"~user/cache"}, []string{}, "not an absolute, clean path"},
		{[]string{cache + "\n"}, []string{}, "control characters"},
		{[]string{filepath.Join(home, "missing")}, []string{filepath.Join(home, "missing")}, "is not a folder"},
		{[]string{file}, []string{file}, "is not a folder"},
		{many, many[:maxWritable], "at most 10 folders"},
	}
	for _, c := range cases {
		err := checkWritable(c.list, home)
		switch {
		case c.err == "" && err != nil:
			t.Errorf("check(%q) = %v", c.list, err)
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("check(%q) = %v, want %q", c.list, err, c.err)
		}
		got := normalizeSettings(base(func(s *Settings) { s.SandboxWritable = c.list })).SandboxWritable
		if !reflect.DeepEqual(got, c.kept) {
			t.Errorf("normalize(%q) = %q, want %q", c.list, got, c.kept)
		}
	}
}

func TestScriptOptions(t *testing.T) {
	if opts := scriptOptions(base(func(s *Settings) { s.Sandbox, s.SandboxWritable = SandboxOff, []string{"/c"} }), "/home/me"); opts.Sandbox != nil {
		t.Errorf("sandbox off runs sandboxed: %+v", opts)
	}
	want := feature.Sandbox{Network: feature.NetworkLoopback, Writable: []string{}}
	if opts := scriptOptions(base(nil), "/home/me"); opts.Sandbox == nil || !reflect.DeepEqual(*opts.Sandbox, want) {
		t.Errorf("the default does not confine with its own loopback and no extra folders: %+v", opts.Sandbox)
	}
	opts := scriptOptions(base(func(s *Settings) {
		s.Sandbox, s.SandboxNetwork, s.SandboxWritable = SandboxOn, NetworkOn, []string{"~/.cache/go-build", "/opt/cache"}
		s.SandboxLocalSockets, s.SandboxTerminals = true, true
	}), "/home/me")
	want = feature.Sandbox{Network: feature.NetworkOn, LocalSockets: true, Terminals: true, Writable: []string{"/home/me/.cache/go-build", "/opt/cache"}}
	if opts.Sandbox == nil || !reflect.DeepEqual(*opts.Sandbox, want) {
		t.Errorf("options %+v", opts.Sandbox)
	}
}

// sandboxNetwork as files have it: the boolean of before the loopback
// level, each string, an unknown value and no key at all.
func TestSandboxNetworkFromFile(t *testing.T) {
	cases := map[string]NetworkMode{
		`{"sandboxNetwork": true}`:       NetworkOn,
		`{"sandboxNetwork": false}`:      NetworkLoopback,
		`{"sandboxNetwork": "off"}`:      NetworkOff,
		`{"sandboxNetwork": "loopback"}`: NetworkLoopback,
		`{"sandboxNetwork": "on"}`:       NetworkOn,
		`{"sandboxNetwork": "anything"}`: NetworkOff,
		`{"sandboxNetwork": 1}`:          NetworkOff,
		`{"sandboxNetwork": null}`:       NetworkLoopback,
		`{}`:                             NetworkLoopback,
	}
	for raw, want := range cases {
		s := defaultSettings()
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got := normalizeSettings(s); got.SandboxNetwork != want || got.SandboxLocalSockets || got.SandboxTerminals {
			t.Errorf("%s: %q (sockets %v, terminals %v), want %q", raw, got.SandboxNetwork, got.SandboxLocalSockets, got.SandboxTerminals, want)
		}
	}
	out, err := json.Marshal(base(nil))
	if err != nil || !strings.Contains(string(out), `"sandboxNetwork":"loopback"`) {
		t.Errorf("saved as %s (%v)", out, err)
	}
}

func TestSettingsUseStepModels(t *testing.T) {
	settings.Register(Section)
	for _, c := range []struct {
		name, json string
		want       bool
	}{
		{"missing section", `{}`, true},
		{"missing key", `{"workflows": {"maxAttempts": 2}}`, true},
		{"on", `{"workflows": {"useStepModels": true}}`, true},
		{"off", `{"workflows": {"useStepModels": false}}`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var s settings.Settings
			if err := json.Unmarshal([]byte(c.json), &s); err != nil {
				t.Fatal(err)
			}
			if got := Section.Get(settings.Normalize(s)).UseStepModels; got != c.want {
				t.Errorf("useStepModels = %v, want %v", got, c.want)
			}
		})
	}
}
