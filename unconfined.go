package main

import (
	"errors"
	"fmt"
	"log"
	"runtime"

	"flint/internal/extensions/sandbox"
	"flint/internal/features/extensions"
	"flint/internal/features/workflows"
	"flint/internal/settings"
	"flint/internal/unconfined"
)

// The switches of Settings ▸ Windows ▸ Run without a sandbox
// (docs/design/windows.md, stage c). A switch counts when its setting is on
// and the user confirmed it in a native dialog on this machine; only the
// bindings below ask and record.

// unconfinedWarning says, before a switch is turned on and after, what is not
// protected when kind runs without a sandbox.
func unconfinedWarning(k sandbox.Kind) string {
	switch k {
	case sandbox.KindAgents:
		return "Flint has no sandbox on Windows. An agent you start runs with all your rights: it can read and change any file you can (your other projects, your SSH keys and browser profiles), run any program, and reach any address on the network. Settings that ask for a sandbox (Agent tasks ▸ Sandbox, Confine chats in workspace folders, Only listed hosts) are not enforced on this computer. An agent can also change Flint's settings and turn on the other switches here (script steps, extension programs) without asking you."
	case sandbox.KindScriptSteps:
		return "Flint has no sandbox on Windows. A script step runs a run configuration on code an agent wrote, with all your rights: it can read and change any file you can, run any program, and reach any address on the network. A step can also change Flint's settings and turn on the other switches here (agents, extension programs) without asking you. Flint still asks once per checkout before script steps run without a sandbox."
	case sandbox.KindExtensions:
		return "Flint has no sandbox on Windows. An extension's program runs with all your rights, whatever sandbox its manifest asks for: it can read and change any file you can, run any program, and reach any address on the network. An extension's program can also change Flint's settings and turn on the other switches here (agents, script steps) without asking you. Themes, grammars, snippets and other declarative extensions load either way."
	}
	return ""
}

// overridden lists, as the user reads them, the confinement settings of kind
// that are on and are not enforced while it runs unconfined.
func overridden(k sandbox.Kind, s settings.Settings) []string {
	var out []string
	switch k {
	case sandbox.KindAgents:
		t := s.AgentTasks
		if t.Sandbox != settings.SandboxOff && t.Sandbox != settings.SandboxAuto && t.Sandbox != settings.SandboxDefault {
			out = append(out, "agentTasks.sandbox is “on”")
		}
		if t.WorkspaceConfined() {
			out = append(out, "agentTasks.sandboxWorkspaceChats is “on”")
		}
		if t.Allowlist() {
			out = append(out, "agentTasks.sandboxNetwork is “allowlist”")
		}
	case sandbox.KindScriptSteps:
		w := workflows.Section.Get(s)
		if w.Sandbox != workflows.SandboxOff {
			out = append(out, "workflows.sandbox is “on”")
		}
		if w.Sandbox != workflows.SandboxOff && w.SandboxNetwork != workflows.NetworkOn {
			out = append(out, "workflows.sandboxNetwork is “"+string(w.SandboxNetwork)+"”")
		}
	case sandbox.KindExtensions:
		if extensions.Section.Get(s).RequireSandbox {
			out = append(out, "extensions.requireSandbox is on")
		}
	}
	return out
}

// UnconfinedKindView is one switch for the page.
type UnconfinedKindView struct {
	Kind string `json:"kind"`
	// On is the setting; Confirmed this machine's record of the user's yes.
	On        bool `json:"on"`
	Confirmed bool `json:"confirmed"`
	// Warning is what is not protected; Overridden the confinement settings
	// the switch overrides.
	Warning    string   `json:"warning"`
	Overridden []string `json:"overridden"`
}

// UnconfinedView is what Settings ▸ Windows shows.
type UnconfinedView struct {
	// Applies: this is Windows, where the page is shown.
	Applies bool                 `json:"applies"`
	Kinds   []UnconfinedKindView `json:"kinds"`
	// Error: a switch turned off whose confirmation could not be forgotten
	// (the page shows it; it stays until a later apply succeeds).
	Error string `json:"error"`
}

// UnconfinedView returns the state of the three switches.
func (s *SettingsAPI) UnconfinedView() UnconfinedView { return s.app.unconfinedView() }

func (a *App) unconfinedView() UnconfinedView {
	cur := a.currentSettings()
	confirmed := unconfined.Confirmed(a.configDir)
	v := UnconfinedView{Applies: runtime.GOOS == "windows", Kinds: []UnconfinedKindView{}, Error: a.unconfinedError()}
	for _, k := range sandbox.Kinds {
		v.Kinds = append(v.Kinds, UnconfinedKindView{
			Kind: string(k), On: cur.Windows.AllowUnconfined.Kind(string(k)), Confirmed: confirmed[k],
			Warning: unconfinedWarning(k), Overridden: overridden(k, cur),
		})
	}
	return v
}

// AllowUnconfined turns the switch of kind on or off. Turning on asks the
// native question (the web view cannot answer it) and only a yes saves the
// setting and records the confirmation; turning off saves false and forgets
// the confirmation. It is the one way in: no command, tool, agent
// definition or file turns a switch on.
func (s *SettingsAPI) AllowUnconfined(kind string, on bool) error {
	return s.app.allowUnconfined(kind, on)
}

func (a *App) allowUnconfined(kind string, on bool) error {
	k := sandbox.Kind(kind)
	if !k.Valid() {
		return fmt.Errorf("unknown kind %q", kind)
	}
	set := func(v bool) error {
		_, err := a.updateSettings(func(s settings.Settings) settings.Settings {
			s.Windows.AllowUnconfined = s.Windows.AllowUnconfined.WithKind(kind, v)
			return s
		})
		return err
	}
	if !on {
		if err := set(false); err != nil {
			return err
		}
		return revokeUnconfined(a.configDir, k)
	}
	if serverBuild {
		return errors.New("running without a sandbox can only be turned on in the desktop app")
	}
	if a.currentSettings().Windows.AllowUnconfined.Kind(kind) && unconfined.Confirmed(a.configDir)[k] {
		return nil // already on and confirmed: nothing to ask
	}
	msg := unconfinedWarning(k)
	if o := overridden(k, a.currentSettings()); len(o) > 0 {
		msg += "\n\nNot enforced while this is on: "
		for i, s := range o {
			if i > 0 {
				msg += "; "
			}
			msg += s
		}
		msg += "."
	}
	if !a.askUser("Run "+unconfinedTitle(k)+" without a sandbox?", msg, "Run without a sandbox") {
		return nil
	}
	// Record first, then save: the save applies the settings, which load
	// the record; the other order would apply "on, not confirmed".
	if err := unconfined.Confirm(a.configDir, k); err != nil {
		return err
	}
	if err := set(true); err != nil {
		if rerr := revokeUnconfined(a.configDir, k); rerr != nil {
			return errors.Join(err, rerr)
		}
		return err
	}
	return nil
}

func unconfinedTitle(k sandbox.Kind) string {
	switch k {
	case sandbox.KindScriptSteps:
		return "workflow script steps"
	case sandbox.KindExtensions:
		return "extension programs"
	}
	return "agents"
}

// applyUnconfined installs what is allowed as the sandbox package's policy
// and forgets the confirmation of a switch that is off (turning it off in the
// file takes effect at once and forgets the yes). Called at startup and by
// every settings apply.
func (a *App) applyUnconfined(s settings.Settings) {
	var errs []error
	for _, k := range sandbox.Kinds {
		if !s.Windows.AllowUnconfined.Kind(string(k)) {
			if err := revokeUnconfined(a.configDir, k); err != nil {
				log.Printf("unconfined: %s: %v", k, err)
				errs = append(errs, fmt.Errorf("%s: %w", unconfinedTitle(k), err))
			}
		}
	}
	msg := ""
	if err := errors.Join(errs...); err != nil {
		msg = "A switch you turned off could not be forgotten on this computer, so turning it on in settings.json would allow it again without asking. Close other programs that may hold unconfined.json open and turn the switch off again. " + err.Error()
	}
	a.unconfinedErrMu.Lock()
	a.unconfinedErr = msg
	a.unconfinedErrMu.Unlock()
	unconfined.Install(a.configDir, s)
}

// revokeUnconfined is a variable so a test can make forgetting fail.
var revokeUnconfined = unconfined.Revoke

func (a *App) unconfinedError() string {
	a.unconfinedErrMu.Lock()
	defer a.unconfinedErrMu.Unlock()
	return a.unconfinedErr
}

// workspaceChatsConfined says whether chats outside agent tasks are confined:
// agentTasks.sandboxWorkspaceChats is "on" on a system that has a sandbox.
// Every reader goes through it, none reads the raw setting.
func (a *App) workspaceChatsConfined() bool {
	return workspaceChatsConfined(runtime.GOOS, a.currentSettings().AgentTasks)
}

func workspaceChatsConfined(goos string, t settings.AgentTasks) bool {
	return goos != "windows" && t.WorkspaceConfined()
}

// agentsUnconfined is a variable so a test can make Windows allow agents.
var agentsUnconfined = func() bool {
	on, _ := sandbox.Unconfined(sandbox.KindAgents)
	return on
}

// unconfinedAgentChat reports, for a chat that started without a sandbox,
// what the chat header says: set only where sandbox.Unconfined says the chat
// runs unconfined (Windows, switch on), with the settings that asked for
// confinement and are not enforced.
func (a *App) unconfinedAgentChat() (string, []string) {
	if !agentsUnconfined() {
		return "", nil
	}
	return "Windows: no sandbox", overridden(sandbox.KindAgents, a.currentSettings())
}
