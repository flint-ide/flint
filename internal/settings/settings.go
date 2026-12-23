// Package settings holds the user's preferences (settings.json in the config
// directory): theme (and a custom palette), editor fonts and Vim mode, terminal
// fonts, the default agent, agent CLIs, custom ACP agents, language servers
// and keyboard shortcut overrides, plus the sections features
// register for their own keys (section.go). Loading is forgiving (a hand-edited file never stops Flint
// from starting: bad values fall back to defaults, unknown keys are ignored);
// saving is strict. Nothing secret belongs here: credentials live in the Keychain.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"flint/internal/agent"
	"flint/internal/config"
)

// FileName is the settings file inside the config directory.
const FileName = "settings.json"

// Version is the current schema version, written on every save. Older files are
// read as-is (missing keys get defaults); a migration goes in decode when a key
// changes meaning.
const Version = 1

// Themes.
const (
	ThemeDark   = "dark"
	ThemeLight  = "light"
	ThemeSystem = "system" // follows macOS appearance
)

// Limits for numeric and free-text values.
const (
	MinFontSize      = 8
	MaxFontSize      = 32
	MinLineHeight    = 1.0
	MaxLineHeight    = 2.5
	maxFontFamilyLen = 200
	maxKeymapEntries = 1000
	maxCommandIDLen  = 200
	maxKeysLen       = 64
	maxExcludes      = 100
	maxExcludeLen    = 200
)

// Font is a monospace font setup shared by the editor and terminal sections.
type Font struct {
	FontFamily string  `json:"fontFamily"` // CSS font-family list
	FontSize   int     `json:"fontSize"`   // px
	LineHeight float64 `json:"lineHeight"` // multiple of the font size
}

// EditorSettings is the editor's font plus editing behaviour.
type EditorSettings struct {
	Font
	// VimMode turns on Vim key bindings in every editor.
	VimMode bool `json:"vimMode"`
	// FormatOnSave formats a file with its language server before each save.
	FormatOnSave bool `json:"formatOnSave"`
	// OrganizeImportsOnSave runs the language server's "organize imports"
	// before each save.
	OrganizeImportsOnSave bool `json:"organizeImportsOnSave"`
	// InlayHints shows the language server's hints (parameter names, types)
	// inside the lines.
	InlayHints bool `json:"inlayHints"`
	// SemanticHighlighting lets the language server refine the grammar's
	// syntax colors.
	SemanticHighlighting bool `json:"semanticHighlighting"`
	// CodeLens shows the language server's code lenses after a line.
	CodeLens bool `json:"codeLens"`
	// Breadcrumbs shows the type and function around the cursor above a file.
	Breadcrumbs bool `json:"breadcrumbs"`
	// StickyHeaders keeps the first lines of the function and types around the
	// top of the editor in view while they are scrolled through.
	StickyHeaders bool `json:"stickyHeaders"`
}

// Settings is the whole settings.json document.
type Settings struct {
	Version  int              `json:"version"`
	Theme    string           `json:"theme"`
	Editor   EditorSettings   `json:"editor"`
	Terminal TerminalSettings `json:"terminal"`
	// CustomTheme is the palette used when Theme is "custom".
	CustomTheme CustomTheme `json:"customTheme"`
	// DefaultAgent starts new agent chats ("claude", "codex", a custom
	// agent's id or a defined agent's name); empty means the first
	// installed one.
	DefaultAgent string `json:"defaultAgent"`
	// AutoSave saves modified files when the window loses focus.
	AutoSave bool `json:"autoSave"`
	// NotifyInBackground shows a notification and a Dock badge when a run, a
	// test run or an agent finishes while Flint is in the background.
	NotifyInBackground bool `json:"notifyInBackground"`
	// NotifyOnApproval also notifies when an agent chat waits for the user's
	// approval; it needs NotifyInBackground.
	NotifyOnApproval bool `json:"notifyOnApproval"`
	// NoticeStuck says so when an agent may be stuck: the same command with
	// the same result again and again, or nothing changed for long.
	NoticeStuck bool `json:"noticeStuck"`
	// Keymap overrides command shortcuts: command id → "Mod+Shift+X", or "" to
	// remove the shortcut. Commands not listed keep their default keys.
	Keymap map[string]string `json:"keymap"`
	// WatchExclude are folder names (or globs over one) the file watcher
	// doesn't watch on Linux, on top of the dependency folders (watch.go).
	WatchExclude []string `json:"watchExclude"`
	// Agents configures the agent CLIs by name ("claude", "codex").
	Agents map[string]AgentSettings `json:"agents"`
	// CustomAgents are ACP agents added by the user (see CustomAgent).
	CustomAgents []CustomAgent `json:"customAgents"`
	// CustomLanguageServers are language servers the user added (see
	// CustomLanguageServer); they start only in trusted folders.
	CustomLanguageServers []CustomLanguageServer `json:"customLanguageServers"`
	// LanguageServers configures language servers by language ("go", …).
	LanguageServers map[string]LanguageServerSettings `json:"languageServers"`
	// MCPServer configures what Flint's own MCP server tells agents.
	MCPServer MCPServer `json:"mcpServer"`
	// Completions configures inline suggestions from a code model (editorai.go).
	Completions Completions `json:"completions"`
	// Predictions configures next-edit predictions (editorai.go).
	Predictions Predictions `json:"predictions"`
	// InlineEdit configures "Edit with Agent" on the selection (editorai.go).
	InlineEdit InlineEdit `json:"inlineEdit"`
	// AgentTasks configures agent tasks (worktree folder, branch prefix).
	AgentTasks AgentTasks `json:"agentTasks"`
	// Usage configures the usage dashboard: retention, budgets, prices (usage.go).
	Usage Usage `json:"usage"`
	// Prompts configures the prompt library (prompts.go).
	Prompts Prompts `json:"prompts"`
	// AgentReview configures Review Changes with Agent (review.go).
	AgentReview AgentReview `json:"agentReview"`
	// Orchestration configures agents that start and direct agents (orchestration.go).
	Orchestration Orchestration `json:"orchestration"`
	// Windows holds the Windows-only switches (windows.go).
	Windows Windows `json:"windows"`
	// CI configures following your pull requests' checks (ci.go).
	CI CI `json:"ci"`
	// PRReview configures handing review comments to the agent (prreview.go).
	PRReview PRReview `json:"prReview"`
	// GitHub configures the GitHub host, sign-in and API limits (github.go).
	GitHub GitHub `json:"github"`
	// Sessions configures background terminals (sessions.go).
	Sessions Sessions `json:"sessions"`
	// Debug configures the debuggers' programs (debug.go).
	Debug Debug `json:"debug"`
	// Machines are the remote machines terminals and agents can run on over
	// ssh (machines.go).
	Machines []Machine `json:"machines"`

	// sections are the values of the keys features own (section.go), by key.
	sections map[string]any
	// machineIssues are the entries of Machines that Normalize dropped.
	machineIssues []MachineIssue
}

// Default returns the settings Flint uses when nothing is configured.
func Default() Settings {
	return Settings{
		Version: Version,
		Theme:   ThemeDark,
		Editor: EditorSettings{Font: Font{
			FontFamily: `'JetBrains Mono', 'SF Mono', Menlo, Consolas, monospace`,
			FontSize:   13,
			LineHeight: 1.55,
		}, SemanticHighlighting: true, CodeLens: true, Breadcrumbs: true, StickyHeaders: true},
		Terminal: TerminalSettings{Font: Font{
			FontFamily: `"JetBrains Mono", "SF Mono", Menlo, monospace`,
			FontSize:   13,
			LineHeight: 1.2,
		}, ShellArgs: []string{}},
		NotifyInBackground:    true,
		NotifyOnApproval:      true,
		NoticeStuck:           true,
		Keymap:                map[string]string{},
		WatchExclude:          defaultWatchExclude(),
		Agents:                map[string]AgentSettings{},
		CustomAgents:          []CustomAgent{},
		CustomLanguageServers: []CustomLanguageServer{},
		LanguageServers:       map[string]LanguageServerSettings{},
		MCPServer:             defaultMCPServer(),
		Completions:           defaultCompletions(),
		Predictions:           defaultPredictions(),
		InlineEdit:            defaultInlineEdit(),
		AgentTasks:            defaultAgentTasks(),
		Usage:                 defaultUsage(),
		Prompts:               defaultPrompts(),
		AgentReview:           defaultAgentReview(),
		CI:                    defaultCI(),
		Orchestration:         defaultOrchestration(),
		PRReview:              defaultPRReview(),
		GitHub:                defaultGitHub(),
		Sessions:              defaultSessions(),
		Machines:              []Machine{},
		CustomTheme:           defaultCustomTheme(),
		sections:              sectionDefaults(),
	}
}

// Load reads path. A missing file gives the defaults; an unreadable or malformed
// one gives the defaults and an error (the caller logs it and keeps going).
// Values of the wrong type or out of range fall back to their defaults.
func Load(path string) (Settings, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Default(), fmt.Errorf("read %s: %w", path, err)
	}
	s, err := decode(data)
	if err != nil {
		return Default(), fmt.Errorf("decode %s: %w", path, err)
	}
	return s, nil
}

// decode overlays data on the defaults, so missing keys keep them.
func decode(data []byte) (Settings, error) {
	s := Default()
	err := json.Unmarshal(data, &s)
	// A value of the wrong type ("fontSize": "big") only loses that value:
	// encoding/json keeps decoding the rest.
	var typeErr *json.UnmarshalTypeError
	if err != nil && !errors.As(err, &typeErr) {
		return Default(), err
	}
	return Normalize(s), nil
}

// Normalize replaces every invalid value with its default and drops invalid
// keymap entries; the result always passes Validate.
func Normalize(s Settings) Settings {
	def := Default()
	out := s
	out.Version = Version
	if !validTheme(s.Theme) {
		out.Theme = def.Theme
	}
	out.Editor.Font = normalizeFont(s.Editor.Font, def.Editor.Font)
	out.CustomTheme = normalizeCustomTheme(s.CustomTheme)
	out.Terminal = normalizeTerminal(s.Terminal, def.Terminal)
	out.CustomAgents = normalizeCustomAgents(s.CustomAgents)
	if !validAgent(s.DefaultAgent, out.CustomAgents) {
		out.DefaultAgent = ""
	}
	out.Keymap = make(map[string]string, len(s.Keymap))
	for id, keys := range s.Keymap {
		if len(out.Keymap) >= maxKeymapEntries {
			break
		}
		if validKeymapEntry(id, keys) == nil {
			out.Keymap[id] = keys
		}
	}
	out.WatchExclude = cleanWatchExcludes(s.WatchExclude)
	out.Agents = normalizeAgents(s.Agents)
	out.LanguageServers = normalizeLanguageServers(s.LanguageServers)
	out.CustomLanguageServers = normalizeCustomLanguageServers(s.CustomLanguageServers)
	out.MCPServer = normalizeMCPServer(s.MCPServer)
	out.Completions = normalizeCompletions(s.Completions)
	out.Predictions = normalizePredictions(s.Predictions)
	out.InlineEdit = normalizeInlineEdit(s.InlineEdit)
	out.AgentTasks = normalizeAgentTasks(s.AgentTasks)
	out.Usage = normalizeUsage(s.Usage)
	out.AgentReview = normalizeAgentReview(s.AgentReview, out.CustomAgents)
	out.CI = normalizeCI(s.CI)
	out.Orchestration = normalizeOrchestration(s.Orchestration)
	out.PRReview = normalizePRReview(s.PRReview)
	out.GitHub = normalizeGitHub(s.GitHub)
	out.Sessions = normalizeSessions(s.Sessions)
	out.Debug = normalizeDebug(s.Debug)
	out.Machines, out.machineIssues = NormalizeMachines(s.Machines)
	out.sections = normalizeSections(s)
	return out
}

// CleanExcludes keeps the valid exclude patterns, trimmed and unique, up to the limit.
func CleanExcludes(patterns []string) []string {
	out := []string{}
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if len(out) < maxExcludes && validExclude(p) == nil && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func normalizeFont(f, def Font) Font {
	out := f
	family, err := cleanFontFamily(f.FontFamily)
	if err != nil || family == "" {
		family = def.FontFamily
	}
	out.FontFamily = family
	if f.FontSize < MinFontSize || f.FontSize > MaxFontSize {
		out.FontSize = def.FontSize
	}
	if !validLineHeight(f.LineHeight) {
		out.LineHeight = def.LineHeight
	}
	return out
}

// Validate reports the first invalid value (what Save refuses to write) as a
// *Problem naming its top-level key.
func Validate(s Settings) error {
	for _, c := range checks {
		if err := c.check(s); err != nil {
			return newProblem(c.key, err)
		}
	}
	return checkSections(s)
}

// checks are Validate's checks by top-level key, in file order.
var checks = []struct {
	key   string
	check func(Settings) error
}{
	{"theme", func(s Settings) error {
		if !validTheme(s.Theme) {
			return fmt.Errorf("unknown theme %q", s.Theme)
		}
		return nil
	}},
	{"editor", func(s Settings) error { return validateFont(s.Editor.Font) }},
	{"terminal", func(s Settings) error {
		if err := validateFont(s.Terminal.Font); err != nil {
			return err
		}
		return validateTerminalShell(s.Terminal)
	}},
	{"customTheme", func(s Settings) error { return validateCustomTheme(s.CustomTheme) }},
	{"customAgents", func(s Settings) error { return validateCustomAgents(s.CustomAgents) }},
	{"defaultAgent", func(s Settings) error {
		if !validAgent(s.DefaultAgent, s.CustomAgents) {
			return fmt.Errorf("unsupported agent %q", s.DefaultAgent)
		}
		return nil
	}},
	{"keymap", func(s Settings) error {
		if len(s.Keymap) > maxKeymapEntries {
			return fmt.Errorf("too many shortcut overrides (max %d)", maxKeymapEntries)
		}
		for _, id := range slices.Sorted(maps.Keys(s.Keymap)) { // the same entry every time
			if err := validKeymapEntry(id, s.Keymap[id]); err != nil {
				return err
			}
		}
		return nil
	}},
	{"watchExclude", func(s Settings) error { return validateWatchExcludes(s.WatchExclude) }},
	{"agents", func(s Settings) error { return validateAgents(s.Agents) }},
	{"languageServers", func(s Settings) error { return validateLanguageServers(s.LanguageServers) }},
	{"customLanguageServers", func(s Settings) error { return validateCustomLanguageServers(s.CustomLanguageServers) }},
	{"mcpServer", func(s Settings) error { return validateMCPServer(s.MCPServer) }},
	{"completions", func(s Settings) error { return validateCompletions(s.Completions) }},
	{"predictions", func(s Settings) error { return validatePredictions(s.Predictions) }},
	{"inlineEdit", func(s Settings) error { return validateInlineEdit(s.InlineEdit) }},
	{"agentTasks", func(s Settings) error { return CheckAgentTasks(s.AgentTasks) }},
	{"usage", func(s Settings) error { return CheckUsage(s.Usage) }},
	{"agentReview", func(s Settings) error { return validateAgentReview(s.AgentReview, s.CustomAgents) }},
	{"orchestration", func(s Settings) error { return CheckOrchestration(s.Orchestration) }},
	{"ci", func(s Settings) error { return CheckCI(s.CI) }},
	{"prReview", func(s Settings) error { return CheckPRReview(s.PRReview) }},
	{"github", func(s Settings) error { return CheckGitHub(s.GitHub) }},
	{"sessions", func(s Settings) error { return CheckSessions(s.Sessions) }},
	{"debug", func(s Settings) error { return CheckDebug(s.Debug) }},
	{"machines", func(s Settings) error { return CheckMachines(s.Machines) }},
}

// CheckExcludes reports the first pattern of a list that would not be saved;
// what names the list in the error ("TODO" → "too many TODO exclude patterns").
func CheckExcludes(what string, patterns []string) error {
	if len(patterns) > maxExcludes {
		return fmt.Errorf("too many %s exclude patterns (max %d)", what, maxExcludes)
	}
	for _, p := range patterns {
		if err := validExclude(p); err != nil {
			return err
		}
	}
	return nil
}

// validExclude accepts one gitignore-style glob. Search options join excludes
// with commas, and rg reads a leading "!" as "include", so neither is allowed.
func validExclude(p string) error {
	switch {
	case p == "" || p != strings.TrimSpace(p):
		return fmt.Errorf("invalid exclude pattern %q", p)
	case len(p) > maxExcludeLen:
		return fmt.Errorf("exclude pattern longer than %d characters", maxExcludeLen)
	case strings.HasPrefix(p, "!") || strings.ContainsFunc(p, func(r rune) bool { return r == ',' || unicode.IsControl(r) }):
		return fmt.Errorf("exclude pattern %q may not start with ! or contain commas", p)
	}
	return nil
}

func validateFont(f Font) error {
	family, err := cleanFontFamily(f.FontFamily)
	if err != nil {
		return err
	}
	if family == "" {
		return errors.New("font family is empty")
	}
	if f.FontSize < MinFontSize || f.FontSize > MaxFontSize {
		return fmt.Errorf("font size %d out of range %d–%d", f.FontSize, MinFontSize, MaxFontSize)
	}
	if !validLineHeight(f.LineHeight) {
		return fmt.Errorf("line height %g out of range %g–%g", f.LineHeight, MinLineHeight, MaxLineHeight)
	}
	return nil
}

// CheckFontFamily reports why a font family would not be saved (nil when it would).
func CheckFontFamily(family string) error {
	family, err := cleanFontFamily(family)
	if err == nil && family == "" {
		err = errors.New("font family is empty")
	}
	return err
}

// cleanFontFamily trims a CSS font-family list and rejects characters that could
// end the declaration it is put in.
func cleanFontFamily(family string) (string, error) {
	family = strings.TrimSpace(family)
	if len(family) > maxFontFamilyLen {
		return "", fmt.Errorf("font family longer than %d characters", maxFontFamilyLen)
	}
	if strings.ContainsAny(family, ";{}<>\\\n\r") {
		return "", fmt.Errorf("font family %q contains invalid characters", family)
	}
	return family, nil
}

func validTheme(t string) bool {
	return t == ThemeDark || t == ThemeLight || t == ThemeSystem || t == ThemeCustom
}

func validLineHeight(h float64) bool {
	return !math.IsNaN(h) && h >= MinLineHeight && h <= MaxLineHeight
}

// validAgent: empty (the first installed), a built-in agent, a custom one or
// a name a defined agent may have (internal/agentdefs: the custom agent id
// rule). Definitions are files that come and go, so a defined agent's name is
// accepted without reading them; when it is not available, Flint falls back
// to the first installed agent, as for a missing custom agent.
func validAgent(name string, custom []CustomAgent) bool {
	return name == "" || agent.Valid(agent.Kind(name)) ||
		slices.ContainsFunc(custom, func(c CustomAgent) bool { return c.ID == name }) ||
		(len(name) <= maxCustomAgentID && customAgentIDPattern.MatchString(name))
}

// keysPattern matches shortcuts in the frontend's notation ('Mod+Shift+P',
// 'Alt+F7', 'Mod++'): modifiers joined with '+', then one key.
var keysPattern = regexp.MustCompile(`^(?i:(?:mod|cmd|meta|ctrl|control|alt|option|shift)\+)*(?:\+|[^+\s]+)$`)

func validKeymapEntry(id, keys string) error {
	if id == "" || len(id) > maxCommandIDLen {
		return fmt.Errorf("invalid command id %q", id)
	}
	if keys == "" {
		return nil // shortcut removed
	}
	if len(keys) > maxKeysLen || !keysPattern.MatchString(keys) {
		return fmt.Errorf("invalid shortcut %q for %s", keys, id)
	}
	return nil
}

// Save validates s and writes it atomically (owner-only permissions); it returns
// what was written.
func Save(path string, s Settings) (Settings, error) {
	out, _, err := SaveRev(path, s)
	return out, err
}

// SaveRev is Save that also returns the revision of the bytes written, so the
// caller knows the file's revision without reading it back.
func SaveRev(path string, s Settings) (Settings, string, error) {
	if err := Validate(s); err != nil {
		return Settings{}, "", err
	}
	out := s.Clone()
	out.Version = Version
	out.Editor.FontFamily, _ = cleanFontFamily(s.Editor.FontFamily)
	out.Terminal.FontFamily, _ = cleanFontFamily(s.Terminal.FontFamily)
	out.Terminal.ShellArgs = cloneArgs(s.Terminal.ShellArgs)
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return Settings{}, "", fmt.Errorf("encode %s: %w", path, err)
	}
	if err := config.WriteFileAtomic(writeTarget(path), data, 0o600); err != nil {
		return Settings{}, "", err
	}
	return out, Revision(data, true), nil
}

// writeTarget is the file a save replaces: the resolved target when path is
// a symlink (a dotfiles link stays a link, and the atomic rename happens in
// the target's directory), path itself otherwise, also when it does not
// exist yet or its link does not resolve.
func writeTarget(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// Path is the settings file in the config directory dir.
func Path(dir string) string { return filepath.Join(dir, FileName) }
