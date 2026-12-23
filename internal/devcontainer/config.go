// Package devcontainer finds a project's dev container configurations, says
// what starting one would do to this computer, drives the official
// `devcontainer` CLI and runs commands in the container with `docker exec`
// (docs/design/dev-containers.md). It keeps no state: the feature module
// (internal/features/devcontainer) does.
package devcontainer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"flint/internal/osfile"
	"flint/internal/pathcmp"
	"flint/internal/textsafe"
	"flint/internal/vscodeimport"
)

const (
	// maxConfigs bounds the configurations listed for a project.
	maxConfigs = 30
	// maxConfigSize is far above any real devcontainer.json.
	maxConfigSize = 1 << 20
	fileName      = "devcontainer.json"
	folderName    = ".devcontainer"
)

// ErrUnsupported: Flint has no dev containers on this system.
var ErrUnsupported = errors.New("dev containers work on macOS and Linux only for now")

// Supported reports whether dev containers work on this system.
func Supported() bool { return supported(runtime.GOOS) }

func supported(goos string) bool { return goos == "darwin" || goos == "linux" }

// Config is one configuration of a project.
type Config struct {
	// Path is relative to the project, with slashes.
	Path string `json:"path"`
	// Name is the configuration's own name, else its folder's or "".
	Name string `json:"name"`
}

// Find lists the configurations of the project at root in the places the
// specification names: .devcontainer/devcontainer.json, .devcontainer.json
// and .devcontainer/<name>/devcontainer.json. It only reads files.
func Find(root string) []Config {
	paths := []string{folderName + "/" + fileName, folderName + ".json"}
	entries, _ := os.ReadDir(filepath.Join(root, folderName))
	for _, e := range entries {
		if e.IsDir() && len(paths) < maxConfigs {
			paths = append(paths, folderName+"/"+e.Name()+"/"+fileName)
		}
	}
	out := []Config{}
	for _, p := range paths {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(p))); err != nil || !info.Mode().IsRegular() {
			continue
		}
		c := Config{Path: p}
		if def, err := Load(root, p); err == nil {
			c.Name = def.name()
		}
		if parts := strings.Split(p, "/"); c.Name == "" && len(parts) == 3 {
			c.Name = oneLine(parts[1], maxLine)
		}
		out = append(out, c)
	}
	return out
}

// Definition is a configuration that was read.
type Definition struct {
	// Root is the project's folder, Path the file relative to it.
	Root, Path string
	// raw is the file as written, fields its members.
	raw    []byte
	fields map[string]json.RawMessage
}

// Load reads the configuration at path (one that Find lists) of the project
// at root. A file that leads outside the project is refused: what is asked
// about must be what the repository holds.
func Load(root, path string) (*Definition, error) {
	if !validPath(path) {
		return nil, fmt.Errorf("%q is not a dev container configuration", path)
	}
	data, err := readInside(root, filepath.Join(root, filepath.FromSlash(path)), maxConfigSize)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	clean, err := vscodeimport.StripJSONC(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	d := &Definition{Root: root, Path: path, raw: data}
	if err := json.Unmarshal(clean, &d.fields); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return d, nil
}

// validPath: one of the places the specification names.
func validPath(path string) bool {
	if path == folderName+"/"+fileName || path == folderName+".json" {
		return true
	}
	parts := strings.Split(path, "/")
	return len(parts) == 3 && parts[0] == folderName && parts[2] == fileName &&
		parts[1] != "" && parts[1] != "." && parts[1] != ".." && !strings.ContainsAny(parts[1], "\\\x00")
}

// readInside reads a regular file of at most limit bytes that is inside root
// after links are followed.
func readInside(root, path string, limit int64) ([]byte, error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if !pathcmp.Within(realRoot, real) {
		return nil, errors.New("it is a link to a file outside the project")
	}
	f, err := osfile.OpenRegular(real)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("larger than %d KB", limit>>10)
	}
	return data, nil
}

// dir is the absolute folder of the configuration file.
func (d *Definition) dir() string {
	return filepath.Dir(filepath.Join(d.Root, filepath.FromSlash(d.Path)))
}

func (d *Definition) name() string { return oneLine(d.text("name"), maxLine) }

// text is a member that is a string, "" otherwise.
func (d *Definition) text(key string) string { return asText(d.fields[key]) }

func asText(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

// list is a member that is a string or an array; other values than strings
// are kept as their JSON.
func (d *Definition) list(key string) []string { return asList(d.fields[key]) }

func asList(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		items = []json.RawMessage{raw}
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		if s := asText(it); s != "" {
			out = append(out, s)
		} else {
			out = append(out, string(it))
		}
	}
	return out
}

func asObject(raw json.RawMessage) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(raw, &m)
	return m
}

// commands are the command lines of a lifecycle command: a shell line, a
// program with its arguments, or an object of either, run in parallel.
func commands(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if s := asText(raw); s != "" {
		return []string{s}
	}
	var argv []string
	if json.Unmarshal(raw, &argv) == nil {
		if len(argv) == 0 {
			return nil
		}
		return []string{strings.Join(argv, " ")}
	}
	named := asObject(raw)
	var out []string
	for _, k := range sortedKeys(named) {
		out = append(out, commands(named[k])...)
	}
	if out == nil {
		return []string{string(raw)} // not a form Flint knows: shown as written
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// maxLine bounds one value in a dialog, a menu or a tab.
const maxLine = 200

// oneLine makes a repository's text safe to show: one line, no control or
// direction characters, at most n runes.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(textsafe.Plain(s)), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
