//go:build !windows

package platform

import (
	"os/exec"
	"testing"
)

func TestOpenURL(t *testing.T) {
	var got []string
	old := openCommand
	openCommand = func(link string) *exec.Cmd {
		got = append(got, link)
		return exec.Command("true")
	}
	defer func() { openCommand = old }()

	for _, bad := range []string{"", "file:///etc/passwd", "javascript:alert(1)", "https://", "/tmp/x", "ftp://h/x", "%zz"} {
		if err := OpenURL(bad); err == nil {
			t.Errorf("%q opened", bad)
		}
	}
	if err := OpenURL("https://example.com/a b?q=1"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "https://example.com/a%20b?q=1" {
		t.Fatalf("opened %q", got)
	}
}
