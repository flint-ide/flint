package hostmode

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// File names inside the run directory (docs/ARCHITECTURE.md, "Where Flint
// stores data").
const (
	lockName  = "host.lock"
	sockName  = "host.sock" // on Windows the host's pipe is named after "host" instead (SockAddr)
	tokenName = "host.token"
)

// maxSockPath is the longest socket path used. The kernel's limit is 104
// bytes on macOS and 108 on Linux (sockaddr_un.sun_path including the
// terminating NUL); a margin keeps a fallback decision from depending on the
// platform.
const maxSockPath = 100

// Paths are the files of one host, all inside its run directory.
type Paths struct {
	Dir   string
	Lock  string // flock: one host per config directory
	Sock  string // the Unix socket clients connect to (on Windows: the named pipe's name)
	Token string // the secret clients present in hello
}

func pathsIn(dir string) Paths {
	return Paths{
		Dir: dir, Lock: filepath.Join(dir, lockName),
		Sock: SockAddr(dir, "host"), Token: filepath.Join(dir, tokenName),
	}
}

// RunDir is the run directory of the host that serves configDir: the one
// place both the host and the windows look for its socket and token.
func RunDir(configDir string) string {
	return runDir(runtime.GOOS, configDir, os.Getenv("XDG_RUNTIME_DIR"), os.Getuid())
}

// runDir decides the run directory from its inputs only, so the rule can be
// tested without sockets.
//
// On Linux it is $XDG_RUNTIME_DIR/flint-<hash>: that directory is private to
// the user, on a tmpfs and cleaned at logout, which is what a socket and a
// token want. macOS has no equivalent that is both stable and short, so the
// run directory lives in the config directory, which is the user's own. The
// hash keeps hosts of different config directories (FLINT_CONFIG_DIR) apart
// inside a shared parent.
//
// A path the kernel would refuse for a socket (or no XDG_RUNTIME_DIR) falls
// back to /tmp/flint-<uid>-<hash>; the uid keeps users out of each other's
// names, and the owner check in prepareDir catches a squatter.
func runDir(goos, configDir, xdgRuntime string, uid int) string {
	if goos == "windows" {
		// Always inside the config directory (the user's own); the /tmp
		// fallback exists for the Unix socket path length, which a pipe has
		// no use for.
		return strings.TrimRight(configDir, `\/`) + `\run`
	}
	// Unix targets use forward-slash semantics whatever the host system is.
	configDir = path.Clean(configDir)
	sum := sha256.Sum256([]byte(configDir))
	hash := hex.EncodeToString(sum[:4]) // 8 hex digits

	var dir string
	switch {
	case goos == "linux" && xdgRuntime != "":
		dir = path.Join(xdgRuntime, "flint-"+hash)
	case goos == "linux":
		// No per-user runtime directory (a minimal container, su without a session).
	default:
		dir = path.Join(configDir, "run")
	}
	if dir != "" && len(path.Join(dir, sockName)) <= maxSockPath {
		return dir
	}
	// Literally /tmp, not $TMPDIR: on macOS that is a long per-user path.
	return path.Join("/tmp", "flint-"+strconv.Itoa(uid)+"-"+hash)
}

// SockAddr is where the server called name ("host", "cli") in the run
// directory dir listens: a Unix socket file there, or on Windows a named pipe
// \\.\pipe\flint-<hash>-<name>, in a namespace shared by the whole machine, so the
// hash covers the user's SID and the run directory (lower-cased: paths are
// case-insensitive there, and two spellings of one FLINT_CONFIG_DIR meet one
// host) and keeps users and configurations apart.
func SockAddr(dir, name string) string {
	return sockAddr(runtime.GOOS, dir, currentSID(), name)
}

// sockAddr decides the address from its inputs only, so the rule is tested on
// every system.
func sockAddr(goos, dir, sid, name string) string {
	if goos != "windows" {
		return path.Join(dir, name+".sock")
	}
	dir = strings.ToLower(strings.TrimRight(strings.ReplaceAll(dir, "/", `\`), `\`))
	sum := sha256.Sum256([]byte(sid + "\x00" + dir))
	return `\\.\pipe\flint-` + hex.EncodeToString(sum[:8]) + "-" + name
}
