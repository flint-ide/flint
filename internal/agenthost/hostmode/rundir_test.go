package hostmode

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func hash8(configDir string) string {
	sum := sha256.Sum256([]byte(configDir))
	return hex.EncodeToString(sum[:4])
}

func TestRunDir(t *testing.T) {
	long := "/" + strings.Repeat("d", 120)
	// A config dir for which <configDir>/run/host.sock is exactly the limit, and one byte over.
	exact := "/" + strings.Repeat("e", maxSockPath-len("/run/host.sock")-1)
	over := exact + "e"

	tests := []struct {
		name      string
		goos      string
		configDir string
		xdg       string
		uid       int
		want      string
	}{
		{"linux uses XDG_RUNTIME_DIR", "linux", "/home/a/.config/flint", "/run/user/1000", 1000,
			"/run/user/1000/flint-" + hash8("/home/a/.config/flint")},
		{"linux without XDG_RUNTIME_DIR", "linux", "/home/a/.config/flint", "", 1000,
			"/tmp/flint-1000-" + hash8("/home/a/.config/flint")},
		{"linux with a long XDG_RUNTIME_DIR", "linux", "/home/a/.config/flint", long, 1000,
			"/tmp/flint-1000-" + hash8("/home/a/.config/flint")},
		{"darwin keeps it in the config dir", "darwin", "/Users/a/Library/Application Support/flint", "", 501,
			"/Users/a/Library/Application Support/flint/run"},
		{"darwin ignores XDG_RUNTIME_DIR", "darwin", "/Users/a/cfg", "/run/user/501", 501, "/Users/a/cfg/run"},
		{"darwin with a long config dir falls back", "darwin", long, "", 501, "/tmp/flint-501-" + hash8(long)},
		{"a socket path of exactly the limit stays", "darwin", exact, "", 501, exact + "/run"},
		{"one byte over falls back", "darwin", over, "", 501, "/tmp/flint-501-" + hash8(over)},
		{"windows: inside the config dir, never /tmp", "windows", `C:\Users\a\AppData\Roaming\flint`, "", 0,
			`C:\Users\a\AppData\Roaming\flint\run`},
		{"windows: a long config dir stays", "windows", `C:\` + strings.Repeat("d", 200), "", 0, `C:\` + strings.Repeat("d", 200) + `\run`},
		{"windows: a trailing separator goes", "windows", `D:\cfg\`, "", 0, `D:\cfg\run`},
		{"the config dir is cleaned before hashing", "linux", "/home/a/cfg/", "/run/user/7", 7,
			"/run/user/7/flint-" + hash8("/home/a/cfg")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runDir(tt.goos, tt.configDir, tt.xdg, tt.uid)
			if got != tt.want {
				t.Errorf("runDir = %q, want %q", got, tt.want)
			}
			if sock := path.Join(got, sockName); tt.goos != "windows" && len(sock) > maxSockPath {
				t.Errorf("socket path %q is %d bytes, over %d", sock, len(sock), maxSockPath)
			}
		})
	}
}

func TestRunDirDiffersPerConfigDir(t *testing.T) {
	a := runDir("linux", "/a", "/run/user/1", 1)
	b := runDir("linux", "/b", "/run/user/1", 1)
	if a == b {
		t.Errorf("two config dirs share %q", a)
	}
}

func TestPathsAreInsideTheRunDir(t *testing.T) {
	p := pathsIn("/r")
	wantSock := "/r/host.sock"
	if runtime.GOOS == "windows" {
		wantSock = p.Sock // a named pipe by design
		if !strings.HasPrefix(p.Sock, `\\.\pipe\flint-`) {
			t.Errorf("sock = %q, want a named pipe", p.Sock)
		}
	}
	if p.Dir != "/r" || p.Lock != filepath.Join("/r", "host.lock") || p.Sock != wantSock || p.Token != filepath.Join("/r", "host.token") {
		t.Errorf("paths = %+v", p)
	}
}

func TestSockAddr(t *testing.T) {
	const sid, other = "S-1-5-21-1-2-3-1001", "S-1-5-21-1-2-3-1002"
	winA := sockAddr("windows", `C:\Users\a\AppData\Roaming\flint\run`, sid, "host")
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"linux", sockAddr("linux", "/run/user/1/flint-ab", "", "host"), "/run/user/1/flint-ab/host.sock"},
		{"darwin cli", sockAddr("darwin", "/Users/a/cfg/run", "", "cli"), "/Users/a/cfg/run/cli.sock"},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, tt.got, tt.want)
		}
	}
	re := regexp.MustCompile(`^\\\\\.\\pipe\\flint-[0-9a-f]{16}-host$`)
	if !re.MatchString(winA) {
		t.Errorf("windows host pipe = %q", winA)
	}
	if cli := sockAddr("windows", `C:\Users\a\AppData\Roaming\flint\run`, sid, "cli"); !strings.HasSuffix(cli, "-cli") || strings.TrimSuffix(cli, "cli") != strings.TrimSuffix(winA, "host") {
		t.Errorf("the two pipes of one run directory share a hash: %q %q", winA, cli)
	}
	// Case and separators do not matter on Windows; the user and the folder do.
	if got := sockAddr("windows", `c:/users/A/appdata/roaming/FLINT/run/`, sid, "host"); got != winA {
		t.Errorf("another spelling of the same directory: %q, want %q", got, winA)
	}
	if got := sockAddr("windows", `C:\Users\a\AppData\Roaming\flint\run`, other, "host"); got == winA {
		t.Error("two users share a pipe name")
	}
	if got := sockAddr("windows", `C:\Users\b\AppData\Roaming\flint\run`, sid, "host"); got == winA {
		t.Error("two run directories share a pipe name")
	}
}
