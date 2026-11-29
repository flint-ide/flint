package runconfig

import (
	"runtime"
	"testing"
)

// A shell line carries an exact command line only on Windows (cmd.exe); a
// command Flint builds from words never does.
func TestShellCmdLine(t *testing.T) {
	c := Shell(`echo "a b" && exit 2`)
	if c.Label != `echo "a b" && exit 2` {
		t.Errorf("Label = %q", c.Label)
	}
	if runtime.GOOS == "windows" {
		if c.CmdLine != `cmd.exe /d /s /c "echo "a b" && exit 2"` {
			t.Errorf("CmdLine = %q", c.CmdLine)
		}
	} else if c.CmdLine != "" || len(c.Args) != 2 || c.Args[0] != "-c" {
		t.Errorf("Shell = %+v, want $SHELL -c on %s", c, runtime.GOOS)
	}
	if n := NewCommand("go", "test"); n.CmdLine != "" {
		t.Errorf("NewCommand CmdLine = %q", n.CmdLine)
	}
}
