//go:build windows

package desktop

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestSelectLine(t *testing.T) {
	const explorer = `C:\Windows\explorer.exe`
	tests := map[string]string{
		`C:\src\a.go`:             `"C:\Windows\explorer.exe" /select,"C:\src\a.go"`,
		`C:\My Files\a, b & c.md`: `"C:\Windows\explorer.exe" /select,"C:\My Files\a, b & c.md"`,
		`C:/src/a.go`:             `"C:\Windows\explorer.exe" /select,"C:\src\a.go"`,
		`\\srv\share\x`:           `"C:\Windows\explorer.exe" /select,"\\srv\share\x"`,
		`src\a.go`:                "",
		`C:\a" /root,"C:\b`:       "",
		"C:\\a\x00b":              "",
		"":                        "",
	}
	for path, want := range tests {
		got, err := selectLine(explorer, path)
		if got != want || (err != nil) != (want == "") {
			t.Errorf("selectLine(%q) = %q, %v; want %q", path, got, err, want)
		}
	}
}

func TestRevealMissingFile(t *testing.T) {
	if err := Reveal(filepath.Join(t.TempDir(), "gone")); err == nil {
		t.Error("a missing file must be an error, not another folder's window")
	}
}

func TestPrefersDark(t *testing.T) {
	const path = `Software\FlintTest\Personalize`
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = k.Close()
		_ = registry.DeleteKey(registry.CURRENT_USER, path)
		_ = registry.DeleteKey(registry.CURRENT_USER, `Software\FlintTest`)
	})
	if !prefersDark(k) {
		t.Error("without the value: want dark, Flint's default")
	}
	for value, want := range map[uint32]bool{0: true, 1: false} {
		if err := k.SetDWordValue("AppsUseLightTheme", value); err != nil {
			t.Fatal(err)
		}
		if got := prefersDark(k); got != want {
			t.Errorf("AppsUseLightTheme=%d: prefersDark = %v, want %v", value, got, want)
		}
	}
}
