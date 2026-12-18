package workflows

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"flint/internal/agent"
	"flint/internal/agentdefs"
	"flint/internal/agenttask"
	"flint/internal/feature"
	"flint/internal/settings"
)

// Settings is the "workflows" key of settings.json:
//
//	"workflows": { "maxAttempts": 3, "nudges": 2, "fallbackAgent": "codex", "resumeAfterMinutes": 60, "resumeInterrupted": true,
//	  "sandbox": "on", "sandboxNetwork": "loopback", "sandboxLocalSockets": false, "sandboxTerminals": false,
//	  "sandboxWritable": ["~/Library/Caches/go-build"],
//	  "waitingCommand": ["/home/me/bin/flint-notify"],
//	  "schedules": [{ "name": "nightly-deps", "workflow": "feature", "folder": "/abs/repo",
//	    "task": "Update the dependencies.", "agent": "", "at": "02:30", "days": ["mon", "fri"] }] }
type Settings struct {
	// MaxAttempts bounds how many times one step is taken before a failing
	// check stops sending the work back by itself and the run waits for the
	// user (Run.Failed's maxAttempts).
	MaxAttempts int `json:"maxAttempts"`
	// Nudges bounds how many times Flint asks an agent or review step's
	// chat again to finish when its turn ended without a result line,
	// before the run waits for the user (0 = never ask).
	Nudges int `json:"nudges"`
	// FallbackAgent takes a step again at once when the step's agent
	// reached its own usage limit ("" = the run is held instead).
	FallbackAgent string `json:"fallbackAgent"`
	// ResumeAfterMinutes resumes a run held by a limit after this many
	// minutes (0 = it waits for the user).
	ResumeAfterMinutes int `json:"resumeAfterMinutes"`
	// ResumeInterrupted continues, at launch, the chat of an agent or
	// review step that was running when Flint quit, instead of failing the
	// step (lifecycle.go). On by default; a missing key keeps it on.
	ResumeInterrupted bool `json:"resumeInterrupted"`
	// Sandbox is "on" (the default, also for a missing or unknown value) to
	// run script steps in the operating system's sandbox; "off" runs them
	// as the user's own runs, after the user's OK once per folder.
	Sandbox string `json:"sandbox"`
	// SandboxNetwork is what a sandboxed script may reach: "off", its own
	// "loopback" (the default) or the network ("on"). The boolean of older
	// files is still read.
	SandboxNetwork NetworkMode `json:"sandboxNetwork"`
	// SandboxLocalSockets lets a sandboxed script open Unix sockets
	// (implied by SandboxNetwork "on").
	SandboxLocalSockets bool `json:"sandboxLocalSockets"`
	// SandboxTerminals lets a sandboxed script open pseudo-terminals.
	SandboxTerminals bool `json:"sandboxTerminals"`
	// SandboxWritable are more folders a sandboxed script may write
	// (absolute, or starting with ~/), e.g. a build cache.
	SandboxWritable []string `json:"sandboxWritable"`
	// Schedules start runs at a time of day (schedule.go).
	Schedules []Schedule `json:"schedules"`
	// ArtifactMaxKiB bounds each file a step must leave (artifacts.go).
	ArtifactMaxKiB int `json:"artifactMaxKiB"`
	// ReviewerAsks: the user answers every tool call of a review step's
	// chat, instead of Flint's read-only reviewer policy (the default).
	ReviewerAsks bool `json:"reviewerAsks"`
	// CodexReview is "allow" to let a review step run on Codex (directly,
	// as a defined agent's engine or as the fallback agent); "" (the
	// default, also for an unknown value) refuses it: Codex runs the
	// commands it considers read-only without asking, so Flint cannot keep
	// a repository's git configuration from running a program for the
	// reviewer (agentsession.UnaskedCommander).
	CodexReview string `json:"codexReview"`
	// UseStepModels (default on) lets a step's model: choose the model of
	// its chat; off, every step runs on the run's agent and its model.
	UseStepModels bool `json:"useStepModels"`
	// WaitingCommand is a program and its arguments that Flint runs when a
	// run starts waiting for the user (waithook.go); empty (the default)
	// runs nothing. It is run as it is written: no shell, and nothing of
	// the run is put into the arguments (the run is described on standard
	// input).
	WaitingCommand []string `json:"waitingCommand"`
}

// CodexReviewAllow is the value of Settings.CodexReview that lets a review
// step run on Codex.
const CodexReviewAllow = "allow"

// The values of Settings.Sandbox.
const (
	SandboxOff = "off"
	SandboxOn  = "on"
)

// NetworkMode is the value of sandboxNetwork.
type NetworkMode string

// The values of Settings.SandboxNetwork.
const (
	NetworkOff      NetworkMode = feature.NetworkOff
	NetworkLoopback NetworkMode = feature.NetworkLoopback
	NetworkOn       NetworkMode = feature.NetworkOn
)

// UnmarshalJSON reads a string, or the boolean sandboxNetwork was before
// the loopback level: true is "on", false "loopback" (it was the default
// and the only way to say "no Internet"; a loopback does not open the
// Internet). Any other value reads as an unknown string, which
// normalizeSettings turns into "off": for the network the closed value is
// the safe one.
func (m *NetworkMode) UnmarshalJSON(data []byte) error {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	switch v := v.(type) {
	case nil: // null: keep the value so far, as for other keys
	case bool:
		*m = NetworkLoopback
		if v {
			*m = NetworkOn
		}
	case string:
		*m = NetworkMode(v)
	default:
		*m = NetworkOff
	}
	return nil
}

// Bounds of the section.
const (
	defaultMaxAttempts = 3
	defaultNudges      = 2
	// maxNudges keeps an agent that never ends with a result line from
	// running turns for long.
	maxNudges = 5
	// maxMaxAttempts keeps a review that never passes from running agents
	// (and the usage budget) for long.
	maxMaxAttempts = 10
	// maxResumeAfter is 12 hours: a provider's limit resets within a day.
	maxResumeAfter = 720
	// maxWritable bounds sandboxWritable.
	maxWritable = settings.MaxSandboxWritable
	// defaultArtifactKiB and maxArtifactKiB bound artifactMaxKiB.
	defaultArtifactKiB = 1024
	maxArtifactKiB     = 16384
	// maxWaitingCommand bounds waitingCommand (the program and its
	// arguments), maxWaitingArg each of them, in bytes.
	maxWaitingCommand = 17
	maxWaitingArg     = 1024
)

// Section is the "workflows" key.
var Section = &settings.Section[Settings]{
	Key:       "workflows",
	Default:   defaultSettings,
	Normalize: normalizeSettings,
	Check:     checkSettings,
	Clone:     cloneSettings,
}

func defaultSettings() Settings {
	return Settings{
		MaxAttempts: defaultMaxAttempts, Nudges: defaultNudges, ResumeInterrupted: true, Sandbox: SandboxOn, SandboxNetwork: NetworkLoopback,
		SandboxWritable: []string{}, Schedules: []Schedule{}, ArtifactMaxKiB: defaultArtifactKiB,
		UseStepModels: true, WaitingCommand: []string{},
	}
}

func cloneSettings(s Settings) Settings {
	s.SandboxWritable = slices.Clone(s.SandboxWritable)
	s.Schedules = slices.Clone(s.Schedules)
	s.WaitingCommand = slices.Clone(s.WaitingCommand)
	for i := range s.Schedules {
		s.Schedules[i].Days = slices.Clone(s.Schedules[i].Days)
	}
	return s
}

// normalizeSettings replaces each value that is out of range with its
// default, as for the built-in keys, and drops the entries of a list that
// break its rules (the extra ones past its bound too). Whether a writable
// folder exists is checked when it is saved and when a script runs, not
// here: a folder on a disk that is not mounted now stays in the settings.
func normalizeSettings(s Settings) Settings {
	s = cloneSettings(s)
	if checkMaxAttempts(s.MaxAttempts) != nil {
		s.MaxAttempts = defaultMaxAttempts
	}
	if checkNudges(s.Nudges) != nil {
		s.Nudges = defaultNudges
	}
	if checkFallback(s.FallbackAgent) != nil {
		s.FallbackAgent = ""
	}
	if checkResumeAfter(s.ResumeAfterMinutes) != nil {
		s.ResumeAfterMinutes = 0
	}
	if checkSandbox(s.Sandbox) != nil {
		s.Sandbox = SandboxOn
	}
	if checkNetwork(s.SandboxNetwork) != nil {
		s.SandboxNetwork = NetworkOff
	}
	if checkArtifactKiB(s.ArtifactMaxKiB) != nil {
		s.ArtifactMaxKiB = defaultArtifactKiB
	}
	if checkCodexReview(s.CodexReview) != nil {
		s.CodexReview = ""
	}
	// A command that breaks a rule is not repaired (a part of it would be
	// another command): nothing runs.
	if len(s.WaitingCommand) == 0 || checkWaitingCommand(s.WaitingCommand) != nil {
		s.WaitingCommand = []string{}
	}
	s.SandboxWritable = settings.NormalizeSandboxWritable(s.SandboxWritable)
	s.Schedules = normalizeSchedules(s.Schedules)
	return s
}

func checkSettings(s Settings) error {
	if err := checkMaxAttempts(s.MaxAttempts); err != nil {
		return err
	}
	if err := checkNudges(s.Nudges); err != nil {
		return err
	}
	if err := checkFallback(s.FallbackAgent); err != nil {
		return err
	}
	if err := checkResumeAfter(s.ResumeAfterMinutes); err != nil {
		return err
	}
	if err := checkSandbox(s.Sandbox); err != nil {
		return err
	}
	if err := checkNetwork(s.SandboxNetwork); err != nil {
		return err
	}
	if err := checkWritable(s.SandboxWritable, userHome()); err != nil {
		return err
	}
	if err := checkArtifactKiB(s.ArtifactMaxKiB); err != nil {
		return err
	}
	if err := checkCodexReview(s.CodexReview); err != nil {
		return err
	}
	if err := checkWaitingCommand(s.WaitingCommand); err != nil {
		return err
	}
	return checkSchedules(s.Schedules)
}

func checkNudges(n int) error {
	if n < 0 || n > maxNudges {
		return fmt.Errorf("workflows.nudges must be between 0 and %d", maxNudges)
	}
	return nil
}

func checkMaxAttempts(n int) error {
	if n < 1 || n > maxMaxAttempts {
		return fmt.Errorf("workflows.maxAttempts must be between 1 and %d", maxMaxAttempts)
	}
	return nil
}

func checkFallback(agent string) error {
	if agent != "" && !agentdefs.ValidName(agent) {
		return fmt.Errorf("workflows.fallbackAgent %q is not an agent's name (lowercase letters, digits and dashes)", agent)
	}
	return nil
}

func checkResumeAfter(n int) error {
	if n < 0 || n > maxResumeAfter {
		return fmt.Errorf("workflows.resumeAfterMinutes must be between 0 (wait for you) and %d", maxResumeAfter)
	}
	return nil
}

func checkArtifactKiB(n int) error {
	if n < 1 || n > maxArtifactKiB {
		return fmt.Errorf("workflows.artifactMaxKiB must be between 1 and %d", maxArtifactKiB)
	}
	return nil
}

func checkSandbox(v string) error {
	if v != SandboxOff && v != SandboxOn {
		return fmt.Errorf("workflows.sandbox must be %q or %q", SandboxOff, SandboxOn)
	}
	return nil
}

func checkNetwork(v NetworkMode) error {
	if v != NetworkOff && v != NetworkLoopback && v != NetworkOn {
		return fmt.Errorf("workflows.sandboxNetwork must be %q, %q or %q", NetworkOff, NetworkLoopback, NetworkOn)
	}
	return nil
}

func checkCodexReview(v string) error {
	if v != "" && v != CodexReviewAllow {
		return fmt.Errorf("workflows.codexReview must be %q or empty", CodexReviewAllow)
	}
	return nil
}

// checkWaitingCommand checks waitingCommand: empty, or a program (a bare
// name, looked up on PATH, or an absolute path: a relative one would run a
// file of whatever folder Flint is in) and a bounded list of single-line
// arguments.
func checkWaitingCommand(argv []string) error {
	if len(argv) == 0 {
		return nil
	}
	if len(argv) > maxWaitingCommand {
		return fmt.Errorf("workflows.waitingCommand has more than %d entries", maxWaitingCommand)
	}
	if argv[0] == "" {
		return errors.New("workflows.waitingCommand: the program (its first entry) is empty")
	}
	if err := agent.CheckPath(argv[0]); err != nil {
		return fmt.Errorf("workflows.waitingCommand: %w", err)
	}
	for _, a := range argv {
		switch {
		case a == "":
			return errors.New("workflows.waitingCommand has an empty entry")
		case len(a) > maxWaitingArg:
			return fmt.Errorf("workflows.waitingCommand has an entry longer than %d bytes", maxWaitingArg)
		case !utf8.ValidString(a) || strings.ContainsFunc(a, unicode.IsControl):
			return fmt.Errorf("workflows.waitingCommand: %q contains a newline or control character", a)
		}
	}
	return nil
}

// checkWritable checks sandboxWritable as it is saved (the check shared
// with agentTasks.sandboxWritable).
func checkWritable(list []string, home string) error {
	return settings.CheckSandboxWritable("workflows.sandboxWritable", list, home)
}

// expandHome replaces a leading ~/ with home.
func expandHome(dir, home string) string {
	if home == "" {
		return dir
	}
	return agenttask.ExpandHome(dir, home)
}

// userHome is the user's home folder ("" when unknown).
func userHome() string {
	home, _ := os.UserHomeDir()
	return home
}
