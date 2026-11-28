package workflows

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"unicode/utf8"
)

// Artifacts (docs/design/workflows.md, "Artifacts"): the files a step must
// leave. When a step that declares them would pass, each is checked in the
// task's worktree (through os.OpenRoot: never outside it, never a link,
// a regular file, not empty, at most workflows.artifactMaxKiB) and copied
// to Flint's folder, where it stays with the run as a record for the user.

// Bounds of the kept copies.
const (
	// maxRunArtifacts bounds the copies one run keeps, in bytes; it bounds
	// what MaxRuns runs keep.
	maxRunArtifacts = 32 << 20
	// maxArtifactShown bounds the text API.Artifact returns.
	maxArtifactShown = 1 << 20
	// artifactsDirName is the folder of the copies in the config folder.
	artifactsDirName = "workflow-artifacts"
)

// Artifact is a file a step left: its path in the worktree, size and
// SHA-256 when the step passed, and whether a copy is kept with the run.
type Artifact struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Kept   bool   `json:"kept"`
}

// notKeptNote says why a file was not copied.
const notKeptNote = "not kept: a run keeps at most 32 MiB"

// artifactsRoot is the folder of every run's copies ("" without a config
// folder: nothing is kept).
func (e *engine) artifactsRoot() string {
	dir := e.host.ConfigDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, artifactsDirName)
}

// keptPath is the copy of step's n-th artifact in run id.
func keptPath(root, id, step string, n int) string {
	return filepath.Join(root, id, step, fmt.Sprint(n))
}

// worktree is the folder of run r's agent task ("" when it is gone).
func (e *engine) worktree(ctx context.Context, r Run) string {
	t, ok := e.host.AgentTasks(ctx, []string{r.Task})[r.Task]
	if !ok || t.Stale {
		return ""
	}
	return t.Worktree
}

// checkArtifacts checks and keeps the files step m of r must leave. The
// error is the reason the step fails, naming the file.
func (e *engine) checkArtifacts(ctx context.Context, r Run, m int) ([]Artifact, error) {
	paths := r.Steps[m].Artifacts
	if len(paths) == 0 {
		return nil, nil
	}
	dir := e.worktree(ctx, r)
	if dir == "" {
		return nil, errors.New("the task's worktree is gone: Flint could not check the files the step must leave")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("Flint could not open the task's worktree to check the files the step must leave: %w", err)
	}
	defer root.Close()
	maxSize := int64(Section.Get(e.host.Settings()).ArtifactMaxKiB) << 10
	used := int64(0)
	for i, rec := range r.Records {
		if i == m {
			continue
		}
		for _, a := range rec.Artifacts {
			if a.Kept {
				used += a.Size
			}
		}
	}
	keep := e.artifactsRoot()
	out := make([]Artifact, 0, len(paths))
	for n, p := range paths {
		data, err := readArtifact(root, p, maxSize)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(data)
		a := Artifact{Path: p, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
		if keep != "" && used+a.Size <= maxRunArtifacts {
			if err := writeKept(keptPath(keep, r.ID, r.Steps[m].ID, n), data); err == nil {
				a.Kept = true
				used += a.Size
			}
		}
		out = append(out, a)
	}
	return out, nil
}

// readArtifact reads the artifact p inside root: a regular file that is not
// a link, not empty, at most maxSize bytes.
func readArtifact(root *os.Root, p string, maxSize int64) ([]byte, error) {
	info, err := root.Lstat(filepath.FromSlash(p))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("the step did not leave %s", p)
	case err != nil:
		return nil, fmt.Errorf("%s is not a file in the worktree: an artifact must be a file in the worktree", p)
	case info.Mode()&fs.ModeSymlink != 0:
		return nil, fmt.Errorf("%s is a link: an artifact must be a file in the worktree", p)
	case !info.Mode().IsRegular():
		return nil, fmt.Errorf("%s is not a file", p)
	case info.Size() == 0:
		return nil, fmt.Errorf("%s is empty", p)
	case info.Size() > maxSize:
		return nil, fmt.Errorf("%s is larger than %d KiB (workflows.artifactMaxKiB)", p, maxSize>>10)
	}
	f, err := root.Open(filepath.FromSlash(p))
	if err != nil {
		return nil, fmt.Errorf("Flint could not read %s: %w", p, err)
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, fmt.Errorf("%s changed while Flint read it", p) // replaced by a link in between
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("Flint could not read %s: %w", p, err)
	case int64(len(data)) > maxSize:
		return nil, fmt.Errorf("%s is larger than %d KiB (workflows.artifactMaxKiB)", p, maxSize>>10)
	case len(data) == 0:
		return nil, fmt.Errorf("%s is empty", p)
	}
	return data, nil
}

// writeKept writes a copy, owner-only, through a temporary file and a rename.
func writeKept(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".kept-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp.Name(), 0o600)); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// sweepArtifacts removes the copies of every run the engine does not hold
// (removed, pruned, or not a run at all).
func (e *engine) sweepArtifacts() {
	root := e.artifactsRoot()
	if root == "" {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	e.mu.Lock()
	known := map[string]bool{}
	for _, r := range e.runs {
		known[r.ID] = true
	}
	e.mu.Unlock()
	for _, ent := range entries {
		if !known[ent.Name()] {
			_ = os.RemoveAll(filepath.Join(root, ent.Name()))
		}
	}
}

// ArtifactContent is a kept copy as the run view shows it: plain text (at
// most 1 MiB, Cut when longer), or Binary with its size.
type ArtifactContent struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Text   string `json:"text"`
	Cut    bool   `json:"cut"`
	Binary bool   `json:"binary"`
}

// artifact reads the kept copy of path, which step's record in run r
// lists.
func (e *engine) artifact(r Run, step, path string) (ArtifactContent, error) {
	i := -1
	for k, s := range r.Steps {
		if s.ID == step {
			i = k
		}
	}
	if i < 0 {
		return ArtifactContent{}, fmt.Errorf("the run has no step %q", step)
	}
	n := -1
	for k, a := range r.Records[i].Artifacts {
		if a.Path == path && a.Kept {
			n = k
		}
	}
	root := e.artifactsRoot()
	if n < 0 || root == "" {
		return ArtifactContent{}, errors.New("Flint keeps no copy of that file for this step")
	}
	// The record lists the files in the step's order: n is the copy's name.
	f, err := os.Open(keptPath(root, r.ID, step, n))
	if err != nil {
		return ArtifactContent{}, errors.New("the kept copy is gone")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxArtifactShown+1))
	if err != nil {
		return ArtifactContent{}, err
	}
	c := ArtifactContent{Path: path, Size: r.Records[i].Artifacts[n].Size}
	if len(data) > maxArtifactShown {
		data, c.Cut = data[:maxArtifactShown], true
		for len(data) > 0 && !utf8.Valid(data) && len(data) > maxArtifactShown-4 {
			data = data[:len(data)-1]
		}
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		c.Binary = true
		return c, nil
	}
	c.Text = string(data)
	return c, nil
}
