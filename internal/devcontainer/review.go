package devcontainer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"flint/internal/pathcmp"
)

const (
	// maxReviewFile bounds a Dockerfile or Compose file that is scanned.
	maxReviewFile = 1 << 20
	// maxHostCommand bounds one initializeCommand in the dialog. A longer
	// one is cut, and the dialog says to read the file.
	maxHostCommand = 600
	// maxListed bounds the entries of one part of the dialog.
	maxListed = 12
)

// Review is what starting a configuration does, as far as the files of the
// repository say it. The dialog that asks before the first start shows it.
type Review struct {
	// HostCommands run on this computer (initializeCommand), before the
	// container exists.
	HostCommands []string
	// Source is what the container is made of ("image golang:1.27",
	// "Dockerfile .devcontainer/Dockerfile", "Compose file …").
	Source []string
	// Features are installed into the image, as root in the container.
	Features []string
	// Risks are the options that weaken the container's isolation or reach
	// this computer.
	Risks []string
	// HostEnv are the names of this computer's environment variables the
	// files read, without the harmless ones every program gets.
	HostEnv []string
}

// Review reads what d and the files it names ask for. It runs nothing.
func (d *Definition) Review() Review {
	r := Review{HostCommands: commands(d.fields["initializeCommand"]), Features: sortedKeys(asObject(d.fields["features"]))}
	env := envNames(d.raw, localEnvName)
	build := asObject(d.fields["build"])

	if img := d.text("image"); img != "" {
		r.Source = append(r.Source, "image "+img)
	}
	if file := d.dockerfile(); file != "" {
		r.Source = append(r.Source, "Dockerfile "+d.shown(file))
	}
	for _, file := range d.composeFiles() {
		r.Source = append(r.Source, "Compose file "+d.shown(file))
		data, err := readInside(d.Root, file, maxReviewFile)
		if err != nil {
			r.Risks = append(r.Risks, fmt.Sprintf("Compose file %s, which Flint cannot check (%v)", d.shown(file), err))
			continue
		}
		if found := composeRisks(data); len(found) > 0 {
			r.Risks = append(r.Risks, d.shown(file)+" mentions "+strings.Join(found, ", "))
		}
		env = append(env, envNames(withoutComments(data), composeEnvName)...)
	}

	// The CLI takes any value JavaScript holds for true.
	if v := d.fields["privileged"]; len(v) > 0 && !slices.Contains([]string{"false", "null", "0", `""`}, string(v)) {
		r.Risks = append(r.Risks, "privileged: the container can do anything to this computer")
	}
	if caps := d.list("capAdd"); len(caps) > 0 {
		r.Risks = append(r.Risks, "added capabilities: "+strings.Join(caps, ", "))
	}
	if opts := d.list("securityOpt"); len(opts) > 0 {
		r.Risks = append(r.Risks, "security options: "+strings.Join(opts, ", "))
	}
	for _, m := range d.list("mounts") {
		if risk := mountRisk(m); risk != "" {
			r.Risks = append(r.Risks, risk)
		}
	}
	if m := d.text("workspaceMount"); m != "" {
		if risk := mountRisk(m); risk != "" {
			r.Risks = append(r.Risks, risk)
		}
	} else if top := gitTop(d.Root); top != "" && len(d.composeFiles()) == 0 {
		r.Risks = append(r.Risks, "mounts the whole repository "+top+", not only this folder")
	}
	if args := d.list("runArgs"); len(args) > 0 {
		r.Risks = append(r.Risks, "docker run options: "+strings.Join(args, " "))
	}
	if args := asList(build["options"]); len(args) > 0 {
		r.Risks = append(r.Risks, "docker build options: "+strings.Join(args, " "))
	}
	context := asText(build["context"])
	if context == "" {
		context = d.text("context")
	}
	if context != "" && !pathcmp.Within(d.Root, filepath.Join(d.dir(), filepath.FromSlash(context))) {
		r.Risks = append(r.Risks, "the build reads a folder outside the project: "+context)
	}
	if ports := d.list("appPort"); len(ports) > 0 {
		r.Risks = append(r.Risks, "opens ports on this computer: "+strings.Join(ports, ", "))
	}
	slices.Sort(env)
	r.HostEnv = slices.Compact(env)
	return r
}

// dockerfile is the absolute path of the Dockerfile d names, "" for none.
func (d *Definition) dockerfile() string {
	name := asText(asObject(d.fields["build"])["dockerfile"])
	if name == "" {
		name = d.text("dockerFile") // the older place, which the CLI still reads
	}
	if name == "" {
		return ""
	}
	return filepath.Join(d.dir(), filepath.FromSlash(name))
}

// composeFiles are the absolute paths of the Compose files d names.
func (d *Definition) composeFiles() []string {
	var out []string
	for _, f := range d.list("dockerComposeFile") {
		out = append(out, filepath.Join(d.dir(), filepath.FromSlash(f)))
	}
	return out
}

// shown is an absolute path relative to the project where it is inside it.
func (d *Definition) shown(path string) string {
	if rel, ok := pathcmp.Rel(d.Root, path); ok {
		return filepath.ToSlash(rel)
	}
	return path
}

// gitTop is the folder of the git repository root is a subfolder of, "" when
// root is a repository's top folder or in none: the CLI mounts that folder.
func gitTop(root string) string {
	for dir := root; ; {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			if dir == root {
				return ""
			}
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
}

// mountRisk describes a mount, "" for one that reaches nothing of this computer:
// a named volume, a tmpfs or the project itself. m is docker's
// "type=bind,source=…,target=…" or the same as a JSON object. Whatever is not
// plainly harmless is shown: a volume's options can mount any folder.
func mountRisk(m string) string {
	if strings.HasPrefix(m, "{") {
		var o struct{ Type, Source, Target string }
		if json.Unmarshal([]byte(m), &o) != nil {
			return "mount " + m
		}
		// The CLI joins the parts like this, so a comma in one starts an option.
		m = "type=" + o.Type + ",source=" + o.Source + ",target=" + o.Target
	}
	if strings.Contains(m, "docker.sock") {
		return "mounts the Docker socket: the container controls Docker, and through it this computer"
	}
	fields, plain := map[string]string{}, !strings.Contains(m, `"`)
	for _, part := range strings.Split(m, ",") {
		k, v, _ := strings.Cut(part, "=")
		switch k {
		case "src":
			k = "source"
		case "dst", "destination":
			k = "target"
		case "type", "source", "target", "readonly", "ro", "consistency":
		default:
			plain = false
		}
		_, twice := fields[k]
		plain = plain && !twice
		fields[k] = v
	}
	source, target := fields["source"], fields["target"]
	switch {
	case !plain || target == "":
		return "mount " + m
	case fields["type"] == "tmpfs",
		fields["type"] == "volume" && !strings.ContainsAny(source, `/\~`),
		fields["type"] == "bind" && source == "${localWorkspaceFolder}":
		return ""
	case fields["type"] != "bind" || source == "":
		return "mount " + m
	}
	return fmt.Sprintf("mounts %s of this computer at %s", source, target)
}

// The names of variables a file reads from this computer's environment.
var (
	// ${localEnv:NAME}, ${localEnv:NAME:default} and the older ${env:NAME}.
	localEnvName = regexp.MustCompile(`\$\{(?:localEnv|env):([^}:]+)`)
	// $NAME, ${NAME} and ${NAME:-default}; "$$" is a dollar sign.
	composeEnvName = regexp.MustCompile(`(?:^|[^$])(?:\$\$)*\$\{?([A-Za-z_][A-Za-z0-9_]*)`)
	envName        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

func envNames(data []byte, pattern *regexp.Regexp) []string {
	var out []string
	for _, m := range pattern.FindAllSubmatch(data, -1) {
		if name := string(m[1]); envName.MatchString(name) && !slices.Contains(baseEnv, name) && !strings.HasPrefix(name, "FLINT_") {
			out = append(out, name)
		}
	}
	return out
}

// composeWords are what a Compose file can ask for that reaches this
// computer. Flint has no YAML parser, and `docker compose config` may fetch
// what a file includes, so a plain scan finds the words and the dialog says
// that the file mentions them.
var composeWords = []struct {
	pattern *regexp.Regexp
	name    string
}{
	{regexp.MustCompile(`(?i)privileged["']?\s*:\s*["']?(true|yes|on|\$)`), "privileged"},
	{regexp.MustCompile(`docker\.sock`), "the Docker socket"},
	{regexp.MustCompile(`cap_add["']?\s*:`), "added capabilities"},
	{regexp.MustCompile(`security_opt["']?\s*:`), "security options"},
	{regexp.MustCompile(`devices["']?\s*:`), "devices of this computer"},
	{regexp.MustCompile(`(network_mode|network|pid|ipc|userns_mode)["']?\s*:\s*["']?host`), "this computer's network or processes"},
	{regexp.MustCompile(`(?m)(-\s*["']?|source["']?\s*:\s*["']?)(~|/|\.\./|\$)[^\s:]*(:|\s*$)`), "folders of this computer"},
	{regexp.MustCompile(`(?m)^\s*["']?(include|extends)["']?\s*:`), "other files it takes in"},
}

func composeRisks(data []byte) []string {
	data = withoutComments(data)
	var out []string
	for _, w := range composeWords {
		if w.pattern.Match(data) {
			out = append(out, w.name)
		}
	}
	return out
}

// withoutComments drops the lines of a YAML file that are comments.
func withoutComments(data []byte) []byte {
	lines := bytes.Split(data, []byte("\n"))
	lines = slices.DeleteFunc(lines, func(l []byte) bool { return bytes.HasPrefix(bytes.TrimSpace(l), []byte("#")) })
	return bytes.Join(lines, []byte("\n"))
}

// Question is the dialog that asks before a start: its title and text.
// changed: the user allowed an earlier version of the files.
func (d *Definition) Question(changed bool) (title, message string) {
	r := d.Review()
	name := d.name()
	if name == "" {
		name = oneLine(filepath.Base(d.Root), maxLine)
	}
	title = fmt.Sprintf("Start the dev container “%s”?", name)
	var b strings.Builder
	if changed {
		b.WriteString("The configuration CHANGED since you allowed it.\n\n")
	}
	fmt.Fprintf(&b, "%s in %s is code from the repository. Start it only if you trust its authors.\n", d.Path, oneLine(d.Root, maxLine))
	if len(r.HostCommands) > 0 {
		section(&b, "Runs on this computer, outside the container:", r.HostCommands, maxHostCommand)
	} else {
		b.WriteString("\nNo command of it runs on this computer outside the container.\n")
	}
	section(&b, "Made from:", append(r.Source, prefixed("feature ", r.Features)...), maxLine)
	section(&b, "Gives the container more than usual:", r.Risks, maxHostCommand)
	section(&b, "Reads these variables of your environment:", r.HostEnv, maxLine)
	if len(d.composeFiles()) > 0 {
		b.WriteString("\nFlint only searches Compose files for known words: read them if you are not sure.")
	}
	b.WriteString("\nThe image and the features can bring options of their own, which these files don't show.")
	return title, b.String()
}

func prefixed(prefix string, items []string) []string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = prefix + s
	}
	return out
}

func section(b *strings.Builder, heading string, items []string, width int) {
	if len(items) == 0 {
		return
	}
	b.WriteString("\n" + heading + "\n")
	cut := false
	for i, s := range items {
		if i == maxListed {
			fmt.Fprintf(b, "  … and %d more: read the file first\n", len(items)-i)
			return
		}
		line := oneLine(s, width)
		cut = cut || strings.HasSuffix(line, "…")
		b.WriteString("  • " + line + "\n")
	}
	if cut {
		b.WriteString("  A line ending in … is cut: read the file first.\n")
	}
}
