package unconfined

import (
	"os"
	"path/filepath"
	"testing"

	"flint/internal/extensions/sandbox"
	"flint/internal/settings"
)

func TestLoad(t *testing.T) {
	on := func(a, s, e bool) settings.Settings {
		st := settings.Default()
		st.Windows.AllowUnconfined = settings.AllowUnconfined{Agents: a, ScriptSteps: s, Extensions: e}
		return st
	}
	for _, tc := range []struct {
		name  string
		file  *string // nil: no file
		s     settings.Settings
		agent bool
		steps bool
		exts  bool
	}{
		{"empty configuration refuses", nil, settings.Default(), false, false, false},
		{"setting on, no record", nil, on(true, true, true), false, false, false},
		{"record, setting off", ptr(`{"confirmed":["agents"]}`), settings.Default(), false, false, false},
		{"both", ptr(`{"confirmed":["agents"]}`), on(true, false, false), true, false, false},
		{"only the confirmed kind", ptr(`{"confirmed":["agents"]}`), on(true, true, true), true, false, false},
		{"two kinds", ptr(`{"confirmed":["scriptSteps","extensions"]}`), on(true, true, true), false, true, true},
		{"garbled file confirms nothing", ptr(`{"confirmed":`), on(true, true, true), false, false, false},
		{"wrong shape", ptr(`{"confirmed":"agents"}`), on(true, true, true), false, false, false},
		{"unknown kind ignored", ptr(`{"confirmed":["future","agents"]}`), on(true, true, true), true, false, false},
	} {
		dir := t.TempDir()
		if tc.file != nil {
			if err := os.WriteFile(filepath.Join(dir, FileName), []byte(*tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		a := Load(dir, tc.s)
		if a.Has(sandbox.KindAgents) != tc.agent || a.Has(sandbox.KindScriptSteps) != tc.steps || a.Has(sandbox.KindExtensions) != tc.exts {
			t.Errorf("%s: agents=%v steps=%v exts=%v", tc.name, a.Has(sandbox.KindAgents), a.Has(sandbox.KindScriptSteps), a.Has(sandbox.KindExtensions))
		}
	}
	if (Allowed{}).Has(sandbox.KindAgents) {
		t.Error("zero Allowed allows")
	}
}

func ptr(s string) *string { return &s }

func TestConfirmRevoke(t *testing.T) {
	dir := t.TempDir()
	if err := Confirm(dir, "bogus"); err == nil {
		t.Error("unknown kind accepted")
	}
	if err := Confirm(dir, sandbox.KindAgents); err != nil {
		t.Fatal(err)
	}
	if err := Confirm(dir, sandbox.KindExtensions); err != nil {
		t.Fatal(err)
	}
	c := Confirmed(dir)
	if !c[sandbox.KindAgents] || !c[sandbox.KindExtensions] || c[sandbox.KindScriptSteps] {
		t.Errorf("confirmed = %v", c)
	}
	if runtimeUnixPerm() {
		fi, err := os.Stat(filepath.Join(dir, FileName))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("file mode %v, %v", fi, err)
		}
	}
	if err := Revoke(dir, sandbox.KindAgents); err != nil {
		t.Fatal(err)
	}
	if c := Confirmed(dir); c[sandbox.KindAgents] || !c[sandbox.KindExtensions] {
		t.Errorf("after revoke = %v", c)
	}
	if err := Revoke(dir, sandbox.KindExtensions); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); !os.IsNotExist(err) {
		t.Errorf("file remains after the last revoke: %v", err)
	}
	if err := Revoke(dir, sandbox.KindAgents); err != nil {
		t.Errorf("revoking what is not confirmed: %v", err)
	}
}

func runtimeUnixPerm() bool { return filepath.Separator == '/' }
