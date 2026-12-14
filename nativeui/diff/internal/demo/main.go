// Command demo shows the diff views on a scratch git repository it builds
// in a temporary folder (a Go file with history and working-tree changes,
// and a merge conflict): demo diff|unified|merge|history [repo]. With a
// repo, it uses that repository's server.go and config.go instead.
//
// The backend here is internal/git and internal/workspace called directly;
// Flint's host would pass an adapter over GitAPI and WorkspaceAPI, which add
// the open-folder and config-file guards before writing.
package main

import (
	"context"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/app"
	giofont "gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"

	"flint/internal/git"
	"flint/internal/workspace"
	"flint/nativeui/diff"
	"flint/nativeui/editor"
	"flint/nativeui/theme"
)

// source is the backend: internal/git and internal/workspace directly.
type source struct{}

func (source) repo(dir, path string) (*git.Repo, string, context.Context, context.CancelFunc, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	r, err := git.Open(ctx, dir)
	if err != nil {
		cancel()
		return nil, "", nil, nil, err
	}
	rel, err := r.Rel(path)
	if err != nil {
		cancel()
		return nil, "", nil, nil, err
	}
	return r, rel, ctx, cancel, nil
}

func (s source) FileAt(dir, rev, path string) (git.Revision, error) {
	r, rel, ctx, cancel, err := s.repo(dir, path)
	if err != nil {
		return git.Revision{}, err
	}
	defer cancel()
	return r.FileAt(ctx, rev, rel)
}

func (source) ReadFile(path string) (workspace.FileContent, error) { return workspace.ReadFile(path) }

func (s source) FileHistory(path string, limit int) (string, []git.FileCommit, error) {
	r, rel, ctx, cancel, err := s.repo(filepath.Dir(path), path)
	if err != nil {
		return "", nil, err
	}
	defer cancel()
	cs, err := r.FileHistory(ctx, rel, limit)
	return r.Root, cs, err
}

func (s source) Conflict(path string) (git.ConflictFile, error) {
	r, rel, ctx, cancel, err := s.repo(filepath.Dir(path), path)
	if err != nil {
		return git.ConflictFile{}, err
	}
	defer cancel()
	return r.Conflict(ctx, rel)
}

func (s source) SaveMergeResult(path, content, expected string, overwrite bool) error {
	r, rel, ctx, cancel, err := s.repo(filepath.Dir(path), path)
	if err != nil {
		return err
	}
	defer cancel()
	return r.SaveResult(ctx, rel, content, expected, overwrite)
}

func (s source) MarkResolved(path, content, expected string, allowMarkers, overwrite bool) error {
	r, rel, ctx, cancel, err := s.repo(filepath.Dir(path), path)
	if err != nil {
		return err
	}
	defer cancel()
	return r.MarkResolved(ctx, rel, content, expected, allowMarkers, overwrite)
}

func main() {
	mode := "diff"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	go func() {
		if err := run(mode); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}()
	app.Main()
}

func run(mode string) error {
	repo := ""
	if len(os.Args) > 2 {
		repo = os.Args[2]
	} else {
		dir, err := os.MkdirTemp("", "diffdemo")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if err := buildRepo(dir); err != nil {
			return err
		}
		repo = dir
	}
	if r, err := filepath.EvalSymlinks(repo); err == nil {
		repo = r
	}
	th := theme.Default(os.Getenv("DEMO_LIGHT") == "")
	th.UIFont = []string{"Go"} // the theme's families aren't installed here
	mono := editor.GoMono()
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(append([]giofont.FontFace{mono}, gofont.Collection()...)))

	w := new(app.Window)
	w.Option(app.Title("nativeui diff demo: "+mode), app.Size(unit.Dp(1300), unit.Dp(820)))
	cfg := diff.Config{Theme: th, Face: mono, Shaper: shaper, Invalidate: w.Invalidate}
	src := source{}
	server := filepath.Join(repo, "server.go")

	var view func(gtx layout.Context) layout.Dimensions
	var focus func(gtx layout.Context)
	// DEMO_STEP runs one action a second after start, for screenshots:
	// "next" (diff: go to the second change), "resolve" (merge: accept
	// both sides of the first conflict, then Mark as Resolved, which asks).
	var step func()
	stepName := os.Getenv("DEMO_STEP")
	switch mode {
	case "diff", "unified":
		v := diff.NewDiffView(cfg, src)
		v.OnOpenFile = func(p string) { fmt.Println("open file", p) }
		if mode == "unified" {
			v.Mode = diff.Unified
		}
		v.Open(diff.Request{RepoRoot: repo, Path: server})
		view, focus = v.Layout, v.Focus
		if stepName == "next" {
			step = func() { v.NextChange(1); v.NextChange(1) }
		}
	case "merge":
		v := diff.NewMergeView(cfg, src, repo, filepath.Join(repo, "config.go"))
		v.OnOpenDiff = func(r diff.Request) { fmt.Printf("open diff %+v\n", r) }
		v.OnResolved = func() { fmt.Println("resolved") }
		view = v.Layout
		if stepName == "resolve" {
			step = func() { v.Resolve(0, diff.AcceptBoth); v.GoConflict(1); v.MarkResolved() }
		}
	case "history":
		v := diff.NewHistoryView(cfg, src, server)
		v.OnOpenDiff = func(r diff.Request) { fmt.Printf("open diff %+v\n", r) }
		view, focus = v.Layout, v.Focus
	default:
		return fmt.Errorf("unknown mode %q (diff, unified, merge, history)", mode)
	}

	var ops op.Ops
	first := true
	start := time.Now()
	if step != nil {
		go func() { time.Sleep(1500 * time.Millisecond); w.Invalidate() }()
	}
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			ops.Reset()
			gtx := app.NewContext(&ops, e)
			if step != nil && time.Since(start) > time.Second {
				step()
				step = nil
			}
			if first && focus != nil {
				focus(gtx)
				first = false
			}
			gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Max.Y))
			view(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

// buildRepo makes a repository with a Go file changed over three commits
// and again in the working tree, and a merge stopped on a conflict in
// config.go.
func buildRepo(dir string) error {
	git := func(args ...string) error {
		cmd := exec.Command("git", append([]string{"-c", "user.name=Ada Lovelace", "-c", "user.email=ada@example.com",
			"-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE=2026-12-01T10:00:00", "GIT_COMMITTER_DATE=2026-12-01T10:00:00")
		out, err := cmd.CombinedOutput()
		if err != nil && args[0] != "merge" {
			return fmt.Errorf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return nil
	}
	write := func(name, content string) error {
		return os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644)
	}
	steps := []func() error{
		func() error { return git("init", "-q") },
		func() error { return write("server.go", serverV1) },
		func() error { return write("config.go", configBase) },
		func() error { return git("add", ".") },
		func() error { return git("commit", "-q", "-m", "Add the server and its config") },
		func() error { return write("server.go", serverV2) },
		func() error { return git("commit", "-q", "-am", "Serve health checks; log requests") },
		func() error { return git("checkout", "-q", "-b", "feature") },
		func() error { return write("config.go", configFeature) },
		func() error { return git("commit", "-q", "-am", "Read the port and timeout from the environment") },
		func() error { return git("checkout", "-q", "main") },
		func() error { return write("config.go", configMain) },
		func() error { return git("commit", "-q", "-am", "Raise the default timeout") },
		func() error { return write("server.go", serverV3) },
		func() error { return git("commit", "-q", "-am", "Shut down gracefully") },
		func() error { return git("merge", "-q", "feature") },
		func() error { return write("server.go", serverWork) },
	}
	for _, s := range steps {
		if err := s(); err != nil {
			return err
		}
	}
	return nil
}
