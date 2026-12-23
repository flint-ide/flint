package instructions

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"flint/internal/feature"
	"flint/internal/instructions"
	"flint/internal/pathcmp"
)

// timeout bounds one check of one repository.
const timeout = 20 * time.Second

// API checks instruction files. It only reads, so it works in Restricted Mode.
type API struct{ host feature.Host }

// File is an instruction file and what it names that isn't there.
type File struct {
	Path     string                 `json:"path"`
	Findings []instructions.Finding `json:"findings"`
}

// Report is a check of the instruction files of the open folders.
type Report struct {
	// Files are all that were read, also those without findings.
	Files []File `json:"files"`
	// Errors say which folders or files could not be checked.
	Errors []string `json:"errors"`
}

// Check checks the text an editor has of the file at path: nothing for a file
// that doesn't instruct agents or is in no open folder.
func (a *API) Check(path, text string) ([]instructions.Finding, error) {
	if !instructions.Is(filepath.ToSlash(path)) || !a.open(path) {
		return []instructions.Finding{}, nil
	}
	ctx, cancel := context.WithTimeout(a.host.Context(), timeout)
	defer cancel()
	r, err := instructions.Open(ctx, filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	rel, err := relative(r, path)
	if err != nil {
		return nil, err
	}
	return r.Check(ctx, rel, text)
}

// CheckAll checks the instruction files of every open folder, as they are on
// disk.
func (a *API) CheckAll() Report { return a.checkAll(a.host.Context()) }

func (a *API) checkAll(ctx context.Context) Report {
	out := Report{Files: []File{}, Errors: []string{}}
	seen := map[string]bool{} // two open folders can be in one repository
	for _, root := range a.host.Roots() {
		if err := a.checkFolder(ctx, root, seen, &out); err != nil {
			out.Errors = append(out.Errors, fmt.Sprintf("%s: %v", root, err))
		}
	}
	return out
}

func (a *API) checkFolder(ctx context.Context, root string, seen map[string]bool, out *Report) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, err := instructions.Open(ctx, root)
	if err != nil {
		return err
	}
	defer r.Close()
	if seen[r.Dir()] {
		return nil
	}
	seen[r.Dir()] = true
	files, err := r.Files(ctx)
	if err != nil {
		return err
	}
	for _, rel := range files {
		path := filepath.Join(r.Dir(), filepath.FromSlash(rel))
		if !a.open(path) {
			continue // the repository is larger than the folder that is open
		}
		found, err := checkFile(ctx, r, rel)
		if err != nil {
			out.Errors = append(out.Errors, fmt.Sprintf("%s: %v", path, err))
			continue
		}
		out.Files = append(out.Files, File{Path: path, Findings: found})
	}
	return nil
}

func checkFile(ctx context.Context, r *instructions.Repo, rel string) ([]instructions.Finding, error) {
	text, err := r.Read(rel)
	if err != nil {
		return nil, err
	}
	return r.Check(ctx, rel, text)
}

func relative(r *instructions.Repo, path string) (string, error) {
	// Git answers with links resolved.
	real, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	path = filepath.Join(real, filepath.Base(path))
	rel, ok := pathcmp.Rel(r.Dir(), path)
	if !ok {
		if dir, err := filepath.EvalSymlinks(r.Dir()); err == nil {
			rel, ok = pathcmp.Rel(dir, path)
		}
	}
	if !ok {
		return "", fmt.Errorf("%s is not inside %s", path, r.Dir())
	}
	return filepath.ToSlash(rel), nil
}

func (a *API) open(path string) bool {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	for _, root := range a.host.Roots() {
		if resolved, err := filepath.EvalSymlinks(root); err == nil && pathcmp.Within(resolved, real) {
			return true
		}
	}
	return false
}
