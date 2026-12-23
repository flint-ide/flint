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
	"slices"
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
	// Written: the script step wrote the file while it ran, so the file is
	// the script's and not one an agent put there before (evidence.go).
	// Recorded in a run with acceptance criteria only.
	Written bool `json:"written,omitempty"`
	// Repo is the repository the file is in, in a run across several
	// ("" for a run in one).
	Repo string `json:"repo,omitempty"`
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

// worktree is the folder step m's files are read from: its repository's
// agent task's ("" when it is gone).
func (e *engine) worktree(ctx context.Context, r Run, m int) string {
	task := r.workTask(m)
	t, ok := e.host.AgentTasks(ctx, []string{task})[task]
	if !ok || t.Stale {
		return ""
	}
	return t.Worktree
}

// checkArtifacts checks and keeps the files step m of r must leave. The
// error is the reason the step fails, naming the file. The bytes of the
// copies it keeps are reserved against the run's bound (reserveKept) until
// release is called, after the step's end recorded them: members of a group
// that end at the same time never keep more than the bound together.
func (e *engine) checkArtifacts(ctx context.Context, r Run, m int) (_ []Artifact, release func(), _ error) {
	reserved := int64(0)
	release = func() { e.releaseKept(r.ID, reserved) }
	paths := r.Steps[m].Artifacts
	if len(paths) == 0 {
		return nil, release, nil
	}
	dir := e.worktree(ctx, r, m)
	if dir == "" {
		return nil, release, errors.New("the task's worktree is gone: Flint could not check the files the step must leave")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, release, fmt.Errorf("Flint could not open the task's worktree to check the files the step must leave: %w", err)
	}
	defer root.Close()
	maxSize := int64(Section.Get(e.host.Settings()).ArtifactMaxKiB) << 10
	keep := e.artifactsRoot()
	out := make([]Artifact, 0, len(paths))
	for n, p := range paths {
		data, err := readArtifact(root, p, maxSize)
		if err != nil {
			release()
			return nil, func() {}, err
		}
		sum := sha256.Sum256(data)
		a := Artifact{Path: p, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]), Repo: r.workRepo(m)}
		if keep != "" && e.reserveKept(r.ID, m, a.Size) {
			if err := writeKept(keptPath(keep, r.ID, r.Steps[m].ID, n), data); err == nil {
				a.Kept = true
				reserved += a.Size
			} else {
				e.releaseKept(r.ID, a.Size)
			}
		}
		out = append(out, a)
	}
	return out, release, nil
}

// watchFiles notes the files script step m must leave as they are before it
// runs. The function it returns marks those of files the script then wrote:
// ones that were not there, or are another file, size or time now.
func (e *engine) watchFiles(ctx context.Context, r Run, m int) func(files []Artifact) []Artifact {
	if len(r.Criteria) == 0 || len(r.Steps[m].Artifacts) == 0 {
		return func(files []Artifact) []Artifact { return files }
	}
	stat := func() map[string]fs.FileInfo {
		root, err := os.OpenRoot(e.worktree(ctx, r, m))
		if err != nil {
			return nil
		}
		defer root.Close()
		out := map[string]fs.FileInfo{}
		for _, p := range r.Steps[m].Artifacts {
			info, err := root.Lstat(filepath.FromSlash(p))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			out[p] = info // nil when it is not there
		}
		return out
	}
	before := stat()
	return func(files []Artifact) []Artifact {
		after := stat()
		if before == nil || after == nil {
			return files // Flint cannot tell: nothing is marked
		}
		files = slices.Clone(files)
		for i, f := range files {
			was, is := before[f.Path], after[f.Path]
			files[i].Written = is != nil && (was == nil || !os.SameFile(was, is) || !was.ModTime().Equal(is.ModTime()) || was.Size() != is.Size())
		}
		return files
	}
}

// reserveKept reserves size bytes of run id's bound for a copy step m
// keeps: what the other steps' records keep and what is reserved already
// (by members ending now) count. It reports whether the copy fits.
func (e *engine) reserveKept(id string, m int, size int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	used := e.reserved[id]
	if i := e.index(id); i >= 0 {
		for k, rec := range e.runs[i].Records {
			if k != m {
				used += recordBytes(rec)
			} else {
				used += outputBytes(rec.Outputs)
			}
		}
	}
	if used+size > maxRunArtifacts {
		return false
	}
	if e.reserved == nil {
		e.reserved = map[string]int64{}
	}
	e.reserved[id] += size
	return true
}

// releaseKept ends a reservation of reserveKept.
func (e *engine) releaseKept(id string, size int64) {
	if size == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.reserved[id] -= size; e.reserved[id] <= 0 {
		delete(e.reserved, id)
	}
}

// keptBytes is the size of the files of list a copy is kept of.
func keptBytes(list []Artifact) int64 {
	n := int64(0)
	for _, a := range list {
		if a.Kept {
			n += a.Size
		}
	}
	return n
}

// withKept records files as what step m left. A copy that would take the
// run past its bound (what the other steps keep counting first) is marked
// not kept: the bound holds in the record whatever order the steps ended
// in, and a stored run is never refused over it.
func (r Run) withKept(m int, files []Artifact) Run {
	r = r.clone()
	used := int64(0)
	for k, rec := range r.Records {
		if k != m {
			used += recordBytes(rec)
		} else {
			used += outputBytes(rec.Outputs)
		}
	}
	files = slices.Clone(files)
	for k := range files {
		if !files[k].Kept {
			continue
		}
		if files[k].Size > maxRunArtifacts-used {
			files[k].Kept = false
			continue
		}
		used += files[k].Size
	}
	r.Records[m].Artifacts = files
	return r
}

// boundKept marks the copies and outputs past the run's bound not kept, in
// step order (a run stored by an engine that let them through), and reports
// whether it changed any.
func boundKept(r Run) (Run, bool) {
	used, changed := int64(0), false
	for i := range r.Records {
		outs := r.Records[i].Outputs
		for k, o := range outs {
			if !o.Kept {
				continue
			}
			if o.Size <= maxRunArtifacts-used {
				used += o.Size
				continue
			}
			if !changed {
				r, changed = r.clone(), true
			}
			outs = slices.Clone(outs) // never changed in place (clone)
			outs[k].Kept = false
			r.Records[i].Outputs = outs
		}
		files := r.Records[i].Artifacts
		for k, a := range files {
			if !a.Kept {
				continue
			}
			if a.Size <= maxRunArtifacts-used {
				used += a.Size
				continue
			}
			if !changed {
				r, changed = r.clone(), true
			}
			files = slices.Clone(files) // never changed in place (clone)
			files[k].Kept = false
			r.Records[i].Artifacts = files
		}
	}
	return r, changed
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

// readKept is the kept copy of path, which step's record in run r lists, and
// where the copy is. A copy that is no longer what the step left is refused:
// the user may approve on what it shows.
func (e *engine) readKept(r Run, step, path string) (data []byte, at string, _ error) {
	i := -1
	for k, s := range r.Steps {
		if s.ID == step {
			i = k
		}
	}
	if i < 0 {
		return nil, "", fmt.Errorf("the run has no step %q", step)
	}
	n := -1
	for k, a := range r.Records[i].Artifacts {
		if a.Path == path && a.Kept {
			n = k
		}
	}
	root := e.artifactsRoot()
	if n < 0 || root == "" {
		return nil, "", errors.New("Flint keeps no copy of that file for this step")
	}
	// The record lists the files in the step's order: n is the copy's name.
	at = keptPath(root, r.ID, step, n)
	f, err := os.Open(at)
	if err != nil {
		return nil, "", errors.New("the kept copy is gone")
	}
	defer f.Close()
	left := r.Records[i].Artifacts[n]
	data, err = io.ReadAll(io.LimitReader(f, left.Size+1))
	if err != nil {
		return nil, "", err
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != left.SHA256 {
		return nil, "", errors.New("the kept copy was changed: it is not what the step left")
	}
	return data, at, nil
}

// artifact is a kept copy as text.
func (e *engine) artifact(r Run, step, path string) (ArtifactContent, error) {
	data, _, err := e.readKept(r, step, path)
	if err != nil {
		return ArtifactContent{}, err
	}
	c := ArtifactContent{Path: path, Size: int64(len(data))}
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
