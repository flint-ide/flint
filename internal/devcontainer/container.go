package devcontainer

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"flint/internal/config"
	"flint/internal/pathcmp"
	"flint/internal/proctree"
	"flint/internal/runconfig"
)

// execVariable marks every process Flint starts in a container, so stopping
// finds it: ending the `docker exec` program does not end what it started.
const execVariable = "FLINT_EXEC"

// maxVariable is the longest variable an env file takes: docker reads the
// file by lines of at most 64 KB.
const maxVariable = 32 << 10

// Container is a running dev container Flint uses for a project.
type Container struct {
	Started
	// Root is the project's folder on this computer.
	Root string
	// Docker is the docker or podman program.
	Docker string
	// EnvFile holds the variables of the user's shell in the container, for
	// `docker exec --env-file`; "" for none.
	EnvFile string
	// Unmapped says why the container does not show the project's own files,
	// "" when it does. Without them only terminals run in it.
	Unmapped string
	// Elevated names what the container really has beyond a usual one.
	Elevated []string
	// project is the Compose project it belongs to, "" for none.
	project string
	// realRoot is Root with links followed, when that is another path.
	realRoot string
	// path is PATH in the container ("" when unknown).
	path string
}

// output runs docker (or the CLI) and returns what it prints; the error has
// the end of its standard error.
func output(ctx context.Context, env []string, stdin []byte, program string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = env
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	proctree.Isolate(cmd)
	cmd.Cancel = func() error { return proctree.Kill(cmd.Process) }
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		msg := strings.TrimSpace(errOut.String())
		if len(msg) > 400 {
			msg = "…" + strings.ToValidUTF8(msg[len(msg)-400:], "")
		}
		if msg == "" {
			return nil, err
		}
		return nil, errors.New(oneLine(msg, 400))
	}
	return out.Bytes(), nil
}

// ErrNotRunning: the container is gone or stopped.
var ErrNotRunning = errors.New("the container is not running")

type inspected struct {
	State struct {
		Running bool
	}
	Mounts []struct {
		Type, Source, Destination string
	}
	Config struct {
		Labels map[string]string
	}
	HostConfig struct {
		Privileged           bool
		CapAdd, SecurityOpt  []string
		NetworkMode, PidMode string
	}
}

// Attach makes the running container s of d usable: it reads its mounts and
// options, checks that it shows the project's files, and asks the CLI once
// for the environment of the user's shell, which it keeps in envFile. env is
// the CLI's environment (Env).
func (d *Definition) Attach(ctx context.Context, t Tools, s Started, env []string, envFile string) (*Container, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	raw, err := output(ctx, nil, nil, t.Docker, "inspect", "--type", "container", s.ID)
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrNotRunning, err)
	}
	var list []inspected
	if err := json.Unmarshal(raw, &list); err != nil || len(list) != 1 {
		return nil, fmt.Errorf("unexpected answer of %s inspect", filepath.Base(t.Docker))
	}
	info := list[0]
	if !info.State.Running {
		return nil, ErrNotRunning
	}
	c := &Container{Started: s, Root: d.Root, Docker: t.Docker, Elevated: info.elevated(), project: info.Config.Labels["com.docker.compose.project"]}
	if real, err := filepath.EvalSymlinks(d.Root); err == nil && real != d.Root {
		c.realRoot = real
	}
	c.Unmapped = c.checkMapped(ctx, d, info)
	// Without the variables commands still run, with the image's own.
	if vars, err := output(ctx, env, nil, t.CLI, d.probeEnv(t, s.ID)...); err == nil {
		data, pathVar := envFileOf(vars)
		if err := config.WriteFileAtomic(envFile, data, 0o600); err != nil {
			return nil, err
		}
		c.EnvFile, c.path = envFile, pathVar
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return c, nil
}

// checkMapped says why paths of the project cannot be mapped to the
// container, "" when they can: the folder must be a mount of this computer's
// files, and the configuration the same file through both names.
func (c *Container) checkMapped(ctx context.Context, d *Definition, info inspected) string {
	kind, at := "", ""
	for _, m := range info.Mounts {
		dest := path.Clean(m.Destination)
		if (dest == "/" || c.Folder == dest || strings.HasPrefix(c.Folder, dest+"/")) && len(dest) >= len(at) {
			kind, at = m.Type, dest
		}
	}
	if kind != "bind" || c.Folder == "/" || c.Root == "/" {
		return "the container has its own copy of the project, not this folder"
	}
	there, err := output(ctx, nil, nil, c.Docker, c.args(ExecOptions{}, "cat", path.Join(c.Folder, d.Path))...)
	if err != nil || !bytes.Equal(there, d.raw) {
		return fmt.Sprintf("%s in the container is not this folder", oneLine(c.Folder, maxLine))
	}
	return ""
}

func (i inspected) elevated() []string {
	var out []string
	h := i.HostConfig
	if h.Privileged {
		out = append(out, "privileged")
	}
	if slices.ContainsFunc(i.Mounts, func(m struct{ Type, Source, Destination string }) bool {
		return strings.Contains(m.Source, "docker.sock") || strings.Contains(m.Destination, "docker.sock")
	}) {
		out = append(out, "Docker socket")
	}
	if h.NetworkMode == "host" {
		out = append(out, "this computer's network")
	}
	if h.PidMode == "host" {
		out = append(out, "this computer's processes")
	}
	if len(h.CapAdd) > 0 {
		out = append(out, "capabilities "+oneLine(strings.Join(h.CapAdd, ", "), maxLine))
	}
	if len(h.SecurityOpt) > 0 {
		out = append(out, "security options "+oneLine(strings.Join(h.SecurityOpt, ", "), maxLine))
	}
	return out
}

// envFileOf turns the output of `env -0` into docker's env file format, one
// NAME=value a line, and returns PATH's value. What describes the probe's own
// process is left out, and so is a value with a line break, which the format
// cannot carry.
func envFileOf(vars []byte) (data []byte, pathVar string) {
	var b bytes.Buffer
	for _, v := range strings.Split(string(vars), "\x00") {
		name, value, ok := strings.Cut(v, "=")
		if !ok || !envName.MatchString(name) || strings.ContainsAny(value, "\r\n") || len(v) > maxVariable {
			continue
		}
		switch name {
		case "_", "SHLVL", "PWD", "OLDPWD", "TERM", execVariable:
			continue
		case "PATH":
			pathVar = value
		}
		b.WriteString(name + "=" + value + "\n")
	}
	return b.Bytes(), pathVar
}

// ExecOptions are how a command runs in the container.
type ExecOptions struct {
	// Dir is where it runs: a folder of this computer inside the project;
	// the project's folder when it is empty or cannot be mapped.
	Dir string
	// Env holds NAME=value pairs of this computer's side; their paths are
	// mapped.
	Env []string
	// Terminal gives it a pseudo-terminal, Input its caller's standard input.
	Terminal, Input bool
	// Mark is the value Signal finds the process and its children by.
	Mark string
}

// args are docker's arguments that run argv in the container.
func (c *Container) args(o ExecOptions, argv ...string) []string {
	dir := c.Folder
	if d, ok := c.Path(o.Dir); ok {
		dir = d
	}
	args := []string{"exec", "--workdir", dir}
	if c.User != "" {
		args = append(args, "--user", c.User)
	}
	if o.Input || o.Terminal {
		args = append(args, "--interactive")
	}
	if c.EnvFile != "" {
		args = append(args, "--env-file", c.EnvFile)
	}
	if o.Terminal {
		args = append(args, "--tty", "--env", "TERM=xterm-256color", "--env", "COLORTERM=truecolor")
	}
	for _, v := range o.Env {
		if strings.Contains(v, "=") { // a bare name would pass this computer's value
			args = append(args, "--env", c.variable(v))
		}
	}
	if o.Mark != "" {
		args = append(args, "--env", execVariable+"="+o.Mark)
	}
	args = append(args, c.ID)
	return append(args, argv...)
}

// variable maps the paths in a NAME=value pair. PATH keeps only the
// project's folders of it, before the container's own.
func (c *Container) variable(v string) string {
	list, ok := strings.CutPrefix(v, "PATH=")
	if !ok || c.path == "" {
		return c.ToContainer(v)
	}
	var dirs []string
	for _, dir := range filepath.SplitList(list) {
		if p, ok := c.Path(dir); ok {
			dirs = append(dirs, p)
		}
	}
	return "PATH=" + strings.Join(append(dirs, c.path), ":")
}

// Command is step as `docker exec` runs it. Paths of the project in its
// arguments become the container's; its label stays.
func (c *Container) Command(step runconfig.Command, o ExecOptions) runconfig.Command {
	argv := []string{c.ToContainer(step.Program)}
	for _, a := range step.Args {
		argv = append(argv, c.ToContainer(a))
	}
	if step.Line != "" {
		argv = []string{"sh", "-c", c.ToContainer(step.Line)}
	}
	o.Env = slices.Concat(o.Env, step.Env)
	return runconfig.Command{Label: step.Label, Program: c.Docker, Args: c.args(o, argv...)}
}

// Running reports ErrNotRunning when the container was stopped or removed.
func (c *Container) Running(ctx context.Context) error {
	out, err := output(ctx, nil, nil, c.Docker, "inspect", "--type", "container", "--format", "{{.State.Running}}", c.ID)
	if err != nil || strings.TrimSpace(string(out)) != "true" {
		return cmp.Or(ctx.Err(), ErrNotRunning)
	}
	return nil
}

// Shell is the user's login shell in the container.
func (c *Container) Shell(mark string) runconfig.Command {
	const script = `s=$(getent passwd "$(id -un)" 2>/dev/null | cut -d: -f7)
case "$s" in */nologin|*/false) s= ;; esac
[ -x "$s" ] || s=$(command -v bash) || s=/bin/sh
SHELL=$s exec "$s" -l`
	return runconfig.Command{Label: "sh", Program: c.Docker, Args: c.args(ExecOptions{Terminal: true, Mark: mark}, "sh", "-c", script)}
}

// ShellLine is a command line that opens a shell, to use outside Flint.
func (c *Container) ShellLine() string {
	args := []string{filepath.Base(c.Docker), "exec", "-it", "-w", c.Folder}
	if c.User != "" {
		args = append(args, "-u", c.User)
	}
	args = append(args, c.ID[:12], "sh")
	for i, a := range args {
		args[i] = runconfig.Quote(a)
	}
	return strings.Join(args, " ")
}

// Signal sends "INT" or "KILL" to every process in the container that has
// mark, the children included.
func (c *Container) Signal(ctx context.Context, mark, signal string) error {
	const script = `for p in /proc/[0-9]*; do
  tr '\0' '\n' <"$p/environ" 2>/dev/null | grep -qxF "$1" && kill -"$2" "${p#/proc/}" 2>/dev/null
done; :`
	plain := *c
	plain.EnvFile = "" // it may be gone already (Forget), and nothing here needs it
	_, err := output(ctx, nil, nil, c.Docker, plain.args(ExecOptions{}, "sh", "-c", script, "sh", execVariable+"="+mark, signal)...)
	return err
}

// LookPath finds a program in the container: a name on the user's PATH or an
// absolute path.
func (c *Container) LookPath(ctx context.Context, name string) (string, error) {
	out, err := output(ctx, nil, nil, c.Docker, c.args(ExecOptions{}, "sh", "-c", `command -v -- "$1"`, "sh", name)...)
	if p := strings.TrimSpace(string(out)); err == nil && path.IsAbs(p) {
		return p, nil
	}
	return "", fmt.Errorf("%s is not in the container", name)
}

// WriteFile puts data at a path of the container, readable for its user.
func (c *Container) WriteFile(ctx context.Context, name string, data []byte) error {
	const script = `umask 077; mkdir -p "$(dirname "$1")" && cat >"$1.new" && mv "$1.new" "$1"`
	_, err := output(ctx, nil, data, c.Docker, c.args(ExecOptions{Input: true}, "sh", "-c", script, "sh", name)...)
	return err
}

// TakeFile reads at most limit bytes of a file of the container and removes
// it, with its folder when that is empty then.
func (c *Container) TakeFile(ctx context.Context, name string, limit int) ([]byte, error) {
	data, err := output(ctx, nil, nil, c.Docker, c.args(ExecOptions{}, "sh", "-c", `head -c "$2" "$1"; e=$?; rm -f "$1"; rmdir "$(dirname "$1")" 2>/dev/null; exit $e`, "sh", name, fmt.Sprint(limit+1))...)
	if err == nil && len(data) > limit {
		err = fmt.Errorf("%s is larger than %d MB", name, limit>>20)
	}
	return data, err
}

var composeProject = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)

// Stop stops the container, with the others of its Compose project.
func (c *Container) Stop(ctx context.Context) error {
	ids := []string{c.ID}
	if composeProject.MatchString(c.project) {
		out, err := output(ctx, nil, nil, c.Docker, "ps", "--quiet", "--no-trunc", "--filter", "label=com.docker.compose.project="+c.project)
		if err != nil {
			return err
		}
		for _, id := range strings.Fields(string(out)) {
			if containerID.MatchString(id) && id != c.ID {
				ids = append(ids, id)
			}
		}
	}
	_, err := output(ctx, nil, nil, c.Docker, append([]string{"stop"}, ids...)...)
	return err
}

// Forget removes what Attach left on this computer.
func (c *Container) Forget() {
	if c.EnvFile != "" {
		_ = os.Remove(c.EnvFile)
	}
}

// Path is the container's name of a path of this computer inside the project.
func (c *Container) Path(host string) (string, bool) {
	if c.Unmapped != "" || host == "" {
		return "", false
	}
	for _, root := range []string{c.Root, c.realRoot} {
		if root == "" {
			continue
		}
		if pathcmp.Same(root, host) {
			return c.Folder, true
		}
		if rel, ok := pathcmp.Rel(root, host); ok {
			return path.Join(c.Folder, filepath.ToSlash(rel)), true
		}
	}
	return "", false
}

// HostPath is this computer's name of a path of the container inside the
// project; false for any other file of the container.
func (c *Container) HostPath(name string) (string, bool) {
	name = path.Clean(name)
	if c.Unmapped != "" || !path.IsAbs(name) {
		return "", false
	}
	if name == c.Folder {
		return c.Root, true
	}
	if rel, ok := strings.CutPrefix(name, c.Folder+"/"); ok {
		return filepath.Join(c.Root, filepath.FromSlash(rel)), true
	}
	return "", false
}

// ToContainer replaces the project's folder in a text (an argument, a shell
// line, a JSON document) with the container's.
func (c *Container) ToContainer(s string) string {
	if c.Unmapped != "" {
		return s
	}
	s = swapFolder(s, c.Root, c.Folder)
	if c.realRoot != "" {
		s = swapFolder(s, c.realRoot, c.Folder)
	}
	return s
}

// ToHost is ToContainer the other way, for what a program printed.
func (c *Container) ToHost(s string) string {
	if c.Unmapped != "" {
		return s
	}
	return swapFolder(s, c.Folder, c.Root)
}

// swapFolder replaces from, where it stands as a whole folder in a path, with
// to: not in /mnt/from, and not in from-other.
func swapFolder(s, from, to string) string {
	if from == to || !strings.Contains(s, from) {
		return s
	}
	var b strings.Builder
	for {
		i := strings.Index(s, from)
		if i < 0 {
			break
		}
		before, after := s[:i], s[i+len(from):]
		starts := before == "" && b.Len() == 0 || strings.HasSuffix(before, "://") || before != "" && !inName(before[len(before)-1])
		ends := after == "" || after[0] == '/' || !inName(after[0])
		b.WriteString(before)
		if starts && ends {
			b.WriteString(to)
		} else {
			b.WriteString(from)
		}
		s = after
	}
	b.WriteString(s)
	return b.String()
}

// inName: a byte that continues a file name or a path.
func inName(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80 || strings.IndexByte("_-./~+@", c) >= 0
}
