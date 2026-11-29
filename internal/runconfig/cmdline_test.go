package runconfig

import (
	"os/exec"
	"testing"
)

// ApplyCmdLine must leave a command without a CmdLine alone on every system.
func TestApplyCmdLineEmpty(t *testing.T) {
	cmd := exec.Command("true")
	Command{Program: "true"}.ApplyCmdLine(cmd)
	if cmd.SysProcAttr != nil {
		t.Errorf("SysProcAttr = %v, want nil", cmd.SysProcAttr)
	}
}
