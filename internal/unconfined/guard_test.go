package unconfined

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestTouchesWindowsSpellings(t *testing.T) {
	f := `C:\Users\me\AppData\Roaming\flint\unconfined.json`
	for p, want := range map[string]bool{
		f: true,
		`c:\users\ME\appdata\roaming\FLINT\UNCONFINED.JSON`:        true,
		`C:/Users/me/AppData/Roaming/flint/unconfined.json`:        true,
		`C:\Users\me\AppData\Roaming\flint\unconfined.json.`:       true,
		`C:\Users\me\AppData\Roaming\flint\unconfined.json .`:      true,
		`C:\Users\me\AppData\Roaming\flint\unconfined.json::$DATA`: true,
		`C:\Users\me\AppData\Roaming\flint\unconfined.json:x`:      true,
		`C:\Users\me\AppData\Roaming\flint.\unconfined.json`:       true,
		`\\?\C:\Users\me\AppData\Roaming\flint\unconfined.json`:    true,
		`C:\Users\me\AppData\Roaming\flint\sub\..\unconfined.json`: true,
		`C:\Users\me\AppData\Roaming\flint`:                        true, // the folder that holds it
		`C:\Users\me\AppData\Roaming`:                              true,
		`C:\Users\me\AppData\Roaming\flint\settings.json`:          false,
		`C:\Users\me\AppData\Roaming\flint\unconfined.json.bak`:    false,
		`C:\Users\me\AppData\Roaming\flintx\unconfined.json`:       false,
		`D:\Users\me\AppData\Roaming\flint\unconfined.json`:        false,
		`C:\src\project\unconfined.json`:                           false,
	} {
		if got := touches("windows", f, p); got != want {
			t.Errorf("touches(windows, %q) = %v, want %v", p, got, want)
		}
	}
	// Unix names are not folded.
	if touches("linux", "/home/me/.config/flint/unconfined.json", "/home/me/.config/flint/unconfined.json.") {
		t.Error("a trailing dot was folded on Linux")
	}
	if !touches("linux", "/home/me/.config/flint/unconfined.json", "/home/me/.config/flint/sub/../unconfined.json") {
		t.Error("an unclean spelling was missed on Linux")
	}
}

func TestGuardWindowsDeviceNamespace(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{`\\.\C:\x\a.txt`, `\??\C:\x`, `\\?\GLOBALROOT\Device\HarddiskVolume3\x`} {
		if err := guard("windows", dir, p); !errors.Is(err, ErrProtected) {
			t.Errorf("%q: %v", p, err)
		}
	}
	for _, p := range []string{`\\?\C:\src\a.go`, `\\?\UNC\srv\share\a.go`, `C:\src\a.go`} {
		if err := guard("windows", dir, p); err != nil {
			t.Errorf("%q: %v", p, err)
		}
	}
}

func TestGuardOnDisk(t *testing.T) {
	cfg := t.TempDir()
	file := filepath.Join(cfg, FileName)
	project := t.TempDir()
	refused := func(p string) bool { return errors.Is(Guard(cfg, p), ErrProtected) }

	if !refused(file) {
		t.Error("the file itself (missing) was allowed")
	}
	if !refused(cfg) {
		t.Error("its folder was allowed")
	}
	if refused(filepath.Join(cfg, "settings.json")) || refused(filepath.Join(project, "a.go")) || refused(filepath.Join(project, FileName)) {
		t.Error("an ordinary file was refused")
	}
	if Guard("", file) != nil {
		t.Error("no config directory refuses")
	}

	if runtime.GOOS != "windows" { // symbolic links need a privilege on Windows
		// A link to the config folder, and a file through it.
		link := filepath.Join(project, "cfg")
		if err := os.Symlink(cfg, link); err != nil {
			t.Fatal(err)
		}
		if !refused(filepath.Join(link, FileName)) {
			t.Error("the file through a linked folder was allowed")
		}
		// A link to the (missing, then present) file.
		fl := filepath.Join(project, "f.json")
		if err := os.WriteFile(file, []byte(`{"confirmed":[]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(file, fl); err != nil {
			t.Fatal(err)
		}
		if !refused(fl) {
			t.Error("a link to the file was allowed")
		}
		// The config folder itself reached through a link.
		cfgLink := filepath.Join(t.TempDir(), "cfglink")
		if err := os.Symlink(cfg, cfgLink); err != nil {
			t.Fatal(err)
		}
		if !refused(file) || !errors.Is(Guard(cfgLink, filepath.Join(cfg, FileName)), ErrProtected) {
			t.Error("a linked config directory was missed")
		}
	}

	// A hard link to the file.
	if err := os.WriteFile(file, []byte(`{"confirmed":[]}`), 0o600); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	hl := filepath.Join(project, "hard.json")
	if err := os.Link(file, hl); err != nil {
		t.Skipf("hard links: %v", err)
	}
	if !refused(hl) {
		t.Error("a hard link to the file was allowed")
	}
}
