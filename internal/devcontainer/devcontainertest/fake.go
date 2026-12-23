// Package devcontainertest has a stand-in for docker and the Dev Container
// CLI: shell scripts that run the "container's" commands on this computer.
// The container's project folder is a link to the project, so the two sides
// name the same files differently, as with a real container.
package devcontainertest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/devcontainer"
)

// ID is the fake container's id.
const ID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// Fake is a fake Docker with one container for one project.
type Fake struct {
	// Dir holds the programs, their state and their log.
	Dir string
	// Folder is the container's name of the project folder.
	Folder string
	t      *testing.T
}

const docker = `#!/bin/sh
here=$(dirname "$0")
echo "docker $*" >>"$here/log"
case "$1" in
inspect)
  [ -f "$here/running" ] || { echo "no such container" >&2; exit 1; }
  case "$*" in *--format*) echo true ;; *) cat "$here/inspect.json" ;; esac ;;
stop) rm -f "$here/running" ;;
ps) ;;
exec)
  shift
  unset $(env | sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p')
  export PATH=/usr/bin:/bin
  while :; do case "$1" in
    --workdir) cd "$2" || exit 126; export PWD; shift 2 ;; # bash (macOS) no longer exports it once unset
    --user) shift 2 ;;
    --interactive|--tty) shift ;;
    --env-file) while IFS= read -r v; do export "$v"; done <"$2"; shift 2 ;;
    --env) export "$2"; shift 2 ;;
    *) break ;;
  esac; done
  shift
  if [ -t 0 ] || ! command -v setsid >/dev/null; then exec "$@"; fi
  exec 3<&0
  setsid "$@" <&3 3<&- & # as in a container: ending this program leaves it running
  wait $! ;;
esac
`

const cli = `#!/bin/sh
here=$(dirname "$0")
echo "devcontainer $*" >>"$here/log"
env >"$here/cli-env"
case "$1" in
--version) echo 0.0.0 ;;
up)
  echo "building the container" >&2
  if [ -f "$here/fail" ]; then
    echo '{"outcome":"error","message":"exit code 1","description":"The build failed."}'
    exit 1
  fi
  [ -f "$here/slow" ] && sleep 60
  touch "$here/running"
  cat "$here/up.json" ;;
exec) cat "$here/env" ;;
esac
`

// New writes the programs and the state of a container that shows root.
func New(t *testing.T, root string) *Fake {
	t.Helper()
	if !devcontainer.Supported() {
		t.Skip("dev containers are not supported here")
	}
	f := &Fake{Dir: t.TempDir(), t: t}
	inside := filepath.Join(t.TempDir(), "workspaces")
	f.Folder = filepath.Join(inside, "app")
	f.must(os.Mkdir(inside, 0o755))
	f.must(os.Symlink(root, f.Folder))
	f.must(os.WriteFile(filepath.Join(f.Dir, "docker"), []byte(docker), 0o755))
	f.must(os.WriteFile(filepath.Join(f.Dir, "devcontainer"), []byte(cli), 0o755))
	f.Mount("bind")
	up, _ := json.Marshal(map[string]string{"outcome": "success", "containerId": ID, "remoteUser": "vscode", "remoteWorkspaceFolder": f.Folder})
	f.Write("up.json", string(up)+"\n")
	f.Environ("PATH="+os.Getenv("PATH"), "HOME="+os.Getenv("HOME"), "IN_CONTAINER=yes")
	return f
}

// Mount sets the kind of mount the project folder is ("bind", "volume").
func (f *Fake) Mount(kind string) {
	f.t.Helper()
	info, _ := json.Marshal([]any{map[string]any{
		"State":      map[string]any{"Running": true},
		"Mounts":     []any{map[string]string{"Type": kind, "Source": "/x", "Destination": f.Folder}},
		"Config":     map[string]any{"Labels": map[string]string{}},
		"HostConfig": map[string]any{"Privileged": true, "CapAdd": []string{"SYS_PTRACE"}},
	}})
	f.Write("inspect.json", string(info))
}

// Environ sets the environment of the container's user.
func (f *Fake) Environ(vars ...string) {
	f.t.Helper()
	f.Write("env", strings.Join(vars, "\x00")+"\x00")
}

// Write puts a file of the programs' state in place ("fail", "slow",
// "running").
func (f *Fake) Write(name, content string) {
	f.t.Helper()
	f.must(os.WriteFile(filepath.Join(f.Dir, name), []byte(content), 0o644))
}

// Read is a file of the programs' state ("log", "cli-env"), "" when missing.
func (f *Fake) Read(name string) string {
	data, _ := os.ReadFile(filepath.Join(f.Dir, name))
	return string(data)
}

// Tools are the programs.
func (f *Fake) Tools() devcontainer.Tools {
	return devcontainer.Tools{CLI: filepath.Join(f.Dir, "devcontainer"), Docker: filepath.Join(f.Dir, "docker")}
}

// Attach marks the container as running and attaches to it with the
// project's configuration at config.
func (f *Fake) Attach(root, config string) *devcontainer.Container {
	f.t.Helper()
	f.Write("running", "")
	d, err := devcontainer.Load(root, config)
	f.must(err)
	s, _, err := devcontainer.ParseUp([]byte(f.Read("up.json")))
	f.must(err)
	c, err := d.Attach(f.t.Context(), f.Tools(), s, os.Environ(), filepath.Join(f.Dir, "exec.env"))
	f.must(err)
	return c
}

func (f *Fake) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}
