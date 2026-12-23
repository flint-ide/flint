package devcontainer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"flint/internal/execpath"
	"flint/internal/runconfig"
)

// The programs Flint drives, unless the settings name others.
const (
	DefaultCLI    = "devcontainer"
	DefaultDocker = "docker"
	// InstallCLI installs the official CLI.
	InstallCLI = "npm install -g @devcontainers/cli"
)

// Tools are the programs found on this computer.
type Tools struct {
	CLI, Docker string
}

// FindTools looks the programs up; "" is the default name. Errors say what to
// install.
func FindTools(cli, docker string) (Tools, error) {
	var t Tools
	var err error
	if cli == "" {
		cli = DefaultCLI
	}
	if docker == "" {
		docker = DefaultDocker
	}
	if t.Docker, err = execpath.Find(docker, nil); err != nil {
		return t, fmt.Errorf("dev containers need Docker (or Podman), and %q wasn't found. Install Docker, or name the program in Settings ▸ Dev Containers", docker)
	}
	if t.CLI, err = execpath.Find(cli, nil); err != nil {
		return t, fmt.Errorf("dev containers need the official Dev Container CLI, and %q wasn't found. Install it with: %s", cli, InstallCLI)
	}
	return t, nil
}

// baseEnv are the variables of this computer the CLI always gets: what docker,
// git and node need to run, no token among them.
var baseEnv = []string{
	"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "TZ", "LANG", "LC_ALL", "LC_CTYPE",
	"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS",
	"DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG", "DOCKER_CERT_PATH", "DOCKER_TLS_VERIFY", "DOCKER_BUILDKIT",
	"CONTAINER_HOST", "XDG_RUNTIME_DIR", "SSH_AUTH_SOCK",
}

// Env is the environment of the CLI: baseEnv and the names the user allowed
// (Review.HostEnv), as lookup knows them. Flint's own variables never are in
// it.
func Env(allowed []string, lookup func(string) (string, bool)) []string {
	var out []string
	for _, name := range slices.Concat(baseEnv, allowed) {
		if strings.HasPrefix(name, "FLINT_") || !envName.MatchString(name) {
			continue
		}
		if v, ok := lookup(name); ok {
			out = append(out, name+"="+v)
		}
	}
	return out
}

// Up is the command that creates and starts the container; rebuild replaces
// an existing one with a new one.
func (d *Definition) Up(t Tools, rebuild bool) runconfig.Command {
	args := append([]string{"up"}, d.target(t)...)
	if rebuild {
		args = append(args, "--remove-existing-container")
	}
	cmd := runconfig.NewCommand(t.CLI, args...)
	cmd.Label = "devcontainer up --config " + runconfig.Quote(d.Path)
	if rebuild {
		cmd.Label += " --remove-existing-container"
	}
	return cmd
}

// probeEnv prints the environment the user's programs have in the container.
func (d *Definition) probeEnv(t Tools, id string) []string {
	return append(append([]string{"exec"}, d.target(t)...), "--container-id", id, "env", "-0")
}

func (d *Definition) target(t Tools) []string {
	return []string{
		"--docker-path", t.Docker,
		"--workspace-folder", d.Root,
		"--config", path.Join(d.Root, d.Path),
	}
}

// Started is what `devcontainer up` answers.
type Started struct {
	ID, User, Folder string
}

var (
	containerID = regexp.MustCompile(`^[0-9a-f]{12,64}$`)
	userName    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,63})?$`)
)

// ParseUp reads a line of the CLI's standard output; ok is false for a line
// that is not its result. The answer comes from a program that ran the
// repository's code, so its parts are checked before they reach a command
// line.
func ParseUp(line []byte) (s Started, ok bool, err error) {
	line = bytes.TrimSpace(line)
	var res struct {
		Outcome     string `json:"outcome"`
		Message     string `json:"message"`
		Description string `json:"description"`
		ContainerID string `json:"containerId"`
		User        string `json:"remoteUser"`
		Folder      string `json:"remoteWorkspaceFolder"`
	}
	if len(line) == 0 || line[0] != '{' || json.Unmarshal(line, &res) != nil || res.Outcome == "" {
		return Started{}, false, nil
	}
	if res.Outcome != "success" {
		why := res.Description
		if why == "" {
			why = "the container did not start"
		}
		// A whole docker command line says nothing the output doesn't.
		if !strings.HasPrefix(res.Message, "Command failed:") {
			why += " " + res.Message
		}
		return Started{}, true, errors.New(oneLine(why, 400))
	}
	s = Started{ID: res.ContainerID, User: res.User, Folder: res.Folder}
	return s, true, s.check()
}

func (s Started) check() error {
	switch {
	case !containerID.MatchString(s.ID):
		return fmt.Errorf("the Dev Container CLI named an unusable container (%s)", oneLine(s.ID, 80))
	case s.User != "" && !userName.MatchString(s.User):
		return fmt.Errorf("the container's user has an unusable name (%s)", oneLine(s.User, 80))
	case !path.IsAbs(s.Folder) || path.Clean(s.Folder) != s.Folder || oneLine(s.Folder, 1000) != s.Folder:
		return fmt.Errorf("the container's project folder is unusable (%s)", oneLine(s.Folder, 80))
	}
	return nil
}
