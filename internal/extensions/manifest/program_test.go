package manifest

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type modeInfo struct{ mode fs.FileMode }

func (m modeInfo) Name() string       { return "f" }
func (m modeInfo) Size() int64        { return 0 }
func (m modeInfo) Mode() fs.FileMode  { return m.mode }
func (m modeInfo) ModTime() time.Time { return time.Time{} }
func (m modeInfo) IsDir() bool        { return m.mode.IsDir() }
func (m modeInfo) Sys() any           { return nil }

// What counts as the extension's program: an executable bit on Unix, an
// .exe or .com on Windows (which has no such bit; scripts are not programs).
func TestExecutableFile(t *testing.T) {
	for _, tc := range []struct {
		name, goos, file string
		mode             fs.FileMode
		want             bool
	}{
		{"unix executable", "linux", "/x/tool", 0o755, true},
		{"unix without the bit", "darwin", "/x/tool", 0o644, false},
		{"unix directory", "linux", "/x/tool", fs.ModeDir | 0o755, false},
		{"windows exe has no bit", "windows", `C:\x\tool.exe`, 0o666, true},
		{"windows upper case", "windows", `C:\x\TOOL.EXE`, 0o666, true},
		{"windows com", "windows", `C:\x\tool.com`, 0o666, true},
		{"windows cmd script", "windows", `C:\x\tool.cmd`, 0o666, false},
		{"windows bat script", "windows", `C:\x\tool.bat`, 0o666, false},
		{"windows no extension", "windows", `C:\x\tool`, 0o666, false},
		{"windows directory", "windows", `C:\x\tool.exe`, fs.ModeDir | 0o777, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := executableFile(tc.goos, tc.file, modeInfo{tc.mode}); got != tc.want {
				t.Errorf("executableFile = %v, want %v", got, tc.want)
			}
		})
	}
}

// On Windows a command without an extension finds its .exe; elsewhere the
// command is used as written.
func TestProgramName(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin", "plain"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, goos, command, want string }{
		{"linux as written", "linux", "bin/tool", "bin/tool"},
		{"windows adds .exe", "windows", "bin/tool", "bin/tool.exe"},
		{"windows keeps an extension", "windows", "bin/tool.cmd", "bin/tool.cmd"},
		{"windows keeps an existing file", "windows", "bin/plain", "bin/plain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := programName(tc.goos, root, tc.command); got != tc.want {
				t.Errorf("programName = %q, want %q", got, tc.want)
			}
		})
	}
}
