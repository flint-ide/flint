//go:build gio && !headless

package main

import (
	"flint/internal/lsp"
	"flint/internal/remote"
	"flint/internal/settings"
	nativesettings "flint/nativeui/settings"
)

// The settings area's Machines, AI in the Editor, Language Servers,
// Debugger and Windows pages on MachinesAPI, CompletionsAPI, LSPAPI,
// DebugAPI and SettingsAPI. A missing API answers as it does with no
// machines, no key, no languages and nothing found.

func (g gioSettings) MachineStatus() []remote.MachineStatus {
	if g.machines == nil {
		return nil
	}
	return g.machines.Status()
}

func (g gioSettings) MachineIssues() []settings.MachineIssue {
	if g.machines == nil {
		return nil
	}
	return g.machines.Issues()
}

func (g gioSettings) CheckMachineList(list []settings.Machine) string {
	if g.machines == nil {
		return errGioModuleOff.Error()
	}
	return g.machines.CheckList(list)
}

func (g gioSettings) CheckMachine(id string) (remote.CheckResult, error) {
	if g.machines == nil {
		return remote.CheckResult{}, errGioModuleOff
	}
	return g.machines.Check(id)
}

func (g gioSettings) InstallSteps() remote.InstallInstructions {
	if g.machines == nil {
		return remote.InstallInstructions{}
	}
	return g.machines.InstallSteps()
}

func (g gioSettings) HasAPIKey() (bool, error) {
	if g.completions == nil {
		return false, errGioModuleOff
	}
	return g.completions.HasAPIKey()
}

func (g gioSettings) SetAPIKey(key string) error {
	if g.completions == nil {
		return errGioModuleOff
	}
	return g.completions.SetAPIKey(key)
}

func (g gioSettings) Languages() []lsp.LanguageInfo {
	if g.lsp == nil {
		return nil
	}
	return g.lsp.Languages()
}

func (g gioSettings) CheckLanguageServer(language string, l settings.LanguageServerSettings) string {
	return g.api.CheckLanguageServer(language, l)
}

func (g gioSettings) CheckCustomLanguageServers(list []settings.CustomLanguageServer) []settings.CustomLanguageCheck {
	return g.api.CheckCustomLanguageServers(list)
}

func (g gioSettings) DebugTools(root string) nativesettings.DebugTools {
	if g.debug == nil {
		return nativesettings.DebugTools{}
	}
	t := g.debug.Tools(root)
	return nativesettings.DebugTools{Python: t.Python, PythonError: t.PythonError, JSDebug: t.JSDebug, JSDebugError: t.JSDebugError, Node: t.Node, NodeError: t.NodeError}
}

func (g gioSettings) UnconfinedView() nativesettings.Unconfined {
	v := g.api.UnconfinedView()
	out := nativesettings.Unconfined{Applies: v.Applies, Error: v.Error}
	for _, k := range v.Kinds {
		out.Kinds = append(out.Kinds, nativesettings.UnconfinedKind{Kind: k.Kind, On: k.On, Confirmed: k.Confirmed, Warning: k.Warning, Overridden: k.Overridden})
	}
	return out
}

func (g gioSettings) AllowUnconfined(kind string, on bool) error {
	return g.api.AllowUnconfined(kind, on)
}
