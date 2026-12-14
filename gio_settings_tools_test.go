//go:build gio && !headless

package main

import (
	"testing"

	"flint/internal/settings"
)

// The tool pages' calls cope with the APIs that are missing, and the
// checks are SettingsAPI's own.
func TestGioSettingsToolsWithoutOptionalAPIs(t *testing.T) {
	g := gioSettings{api: &SettingsAPI{app: &App{}}}
	if g.MachineStatus() != nil || g.MachineIssues() != nil || g.Languages() != nil {
		t.Error("lists without their APIs")
	}
	if g.CheckMachineList(nil) == "" {
		t.Error("CheckMachineList without MachinesAPI passed")
	}
	if _, err := g.CheckMachine("box"); err == nil {
		t.Error("CheckMachine without MachinesAPI: no error")
	}
	if _, err := g.HasAPIKey(); err == nil {
		t.Error("HasAPIKey without CompletionsAPI: no error")
	}
	if err := g.SetAPIKey("k"); err == nil {
		t.Error("SetAPIKey without CompletionsAPI: no error")
	}
	if g.DebugTools("/x") != struct {
		Python, PythonError, JSDebug, JSDebugError, Node, NodeError string
	}{} {
		t.Error("DebugTools without DebugAPI")
	}
	if g.CheckLanguageServer("go", settings.LanguageServerSettings{Command: "-bad"}) == "" {
		t.Error("an invalid server command passed")
	}
	if c := g.CheckCustomLanguageServers([]settings.CustomLanguageServer{{Language: "Bad Id", Command: "x"}}); len(c) != 1 || c[0].Error == "" {
		t.Errorf("custom check %+v", c)
	}
}
