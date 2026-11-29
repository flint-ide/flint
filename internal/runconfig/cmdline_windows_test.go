//go:build windows

package runconfig

import (
	"os/exec"
	"testing"
)

func TestApplyCmdLineWindows(t *testing.T) {
	line := `cmd.exe /d /s /c "go build -o "out dir\app.exe""`
	cmd := exec.Command("cmd.exe", "/d", "/s", "/c", "x")
	Command{CmdLine: line}.ApplyCmdLine(cmd)
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CmdLine != line {
		t.Errorf("CmdLine not applied: %+v", cmd.SysProcAttr)
	}
}
