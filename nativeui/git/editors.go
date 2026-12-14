package git

import (
	"strings"
	"time"

	"gioui.org/f32"

	igit "flint/internal/git"
	"flint/nativeui/editor"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

// Git inside file editors: the change marks against HEAD (lib/gitGutter.ts,
// the baseline effect of FileView.tsx) and the blame column with its gutter
// menu (components/editor/useBlame.ts, lib/blameGutter.ts,
// store/gitHistory.ts). The area follows the files area's editors through
// files.EditorOpened, Edited and EditorClosed and sets only the
// editor.Hooks fields it owns: BlameClick and GutterMenu.

// marksDebounce is how long after an edit the marks are computed again
// (lib/gitGutter.ts DEBOUNCE_MS).
const marksDebounce = 250 * time.Millisecond

// fileEditor is what the area knows of one file editor.
type fileEditor struct {
	path      string
	ed        *editor.Editor
	tree      string // its work tree, "" outside a repository
	treeKnown bool
	baseline  *string // the file at HEAD; nil: no marks (new or untracked)
	marksGen  int
	timer     *time.Timer
	blameGen  int
	blameRoot string
	commits   map[string]igit.BlameCommit // the annotated commits by hash
	marks     []editor.GitMark            // the marks last set; nil: none
	closed    bool
}

func (a *Area) editorOpened(e files.EditorOpened) {
	if old := a.editors[e.Path]; old != nil {
		a.dropEditor(old)
	}
	fe := &fileEditor{path: e.Path, ed: e.Editor}
	a.editors[e.Path] = fe
	e.Editor.Hooks.BlameClick = func(line int) { a.blameClick(fe, line) }
	e.Editor.Hooks.GutterMenu = func(line int, _ f32.Point) { a.gutterMenu(fe, line) }
	shell.Go(a.s, func() (RepoInfo, error) { return a.b.Info(dirname(fe.path)) }, func(i RepoInfo, err error) {
		fe.treeKnown = true
		if err == nil && i.IsRepo {
			fe.tree = i.Root
		}
	})
	a.loadBaseline(fe)
	if a.blame[fe.path] {
		a.runBlame(fe)
	}
}

func (a *Area) editorEdited(e files.Edited) {
	fe := a.editors[e.Path]
	if fe == nil || fe.baseline == nil {
		return
	}
	if fe.timer != nil {
		fe.timer.Stop()
	}
	fe.timer = time.AfterFunc(marksDebounce, func() { a.s.Post(func() { a.computeMarks(fe) }) })
}

func (a *Area) editorClosed(e files.EditorClosed) {
	if fe := a.editors[e.Path]; fe != nil {
		a.dropEditor(fe)
		delete(a.editors, e.Path)
	}
	// Annotations belong to an editor: reopening the file starts without them.
	delete(a.blame, e.Path)
}

func (a *Area) dropEditor(fe *fileEditor) {
	fe.closed = true
	if fe.timer != nil {
		fe.timer.Stop()
	}
}

// loadBaseline reads the file at HEAD of its work tree; files not in HEAD
// get no marks, like IntelliJ. Errors leave the marks as they are (the
// gutter is best-effort).
func (a *Area) loadBaseline(fe *fileEditor) {
	shell.Go(a.s, func() (igit.Revision, error) { return a.b.HeadFile(fe.path) }, func(rev igit.Revision, err error) {
		if err != nil || fe.closed {
			return
		}
		if rev.Exists && !rev.Binary {
			c := rev.Content
			fe.baseline = &c
		} else {
			fe.baseline = nil
		}
		a.computeMarks(fe)
	})
}

// computeMarks asks for the marks of the editor's text against the
// baseline; a newer edit or baseline drops the answer.
func (a *Area) computeMarks(fe *fileEditor) {
	if fe.closed {
		return
	}
	fe.marksGen++
	gen := fe.marksGen
	if fe.baseline == nil {
		fe.marks = nil
		fe.ed.SetGitMarks(nil)
		return
	}
	base, text := *fe.baseline, fe.ed.Text()
	shell.Go(a.s, func() ([]editor.GitMark, error) {
		return gitMarks(a.b.Marks(base, text), lineCount(text)), nil
	}, func(marks []editor.GitMark, _ error) {
		if fe.closed || fe.marksGen != gen || fe.ed.Text() != text {
			return
		}
		fe.marks = marks
		fe.ed.SetGitMarks(marks)
	})
}

// ToggleBlame shows or hides the blame column of a file's editor
// (store/gitHistory.ts toggleBlame).
func (a *Area) ToggleBlame(path string) {
	if path == "" {
		a.s.Toast("Open a file to annotate it", shell.ToastInfo)
		return
	}
	a.SetBlameShown(path, !a.blame[path])
}

// SetBlameShown shows or hides the blame column of a file's editor.
func (a *Area) SetBlameShown(path string, shown bool) {
	if shown {
		a.blame[path] = true
	} else {
		delete(a.blame, path)
	}
	fe := a.editors[path]
	if fe == nil {
		return
	}
	if !shown {
		fe.blameGen++
		fe.ed.SetBlame(nil)
		return
	}
	a.runBlame(fe)
}

// BlameShown reports whether a file's editor shows the blame column.
func (a *Area) BlameShown(path string) bool { return a.blame[path] }

// runBlame blames the editor's text (unsaved edits come back as
// uncommitted lines); typing meanwhile blames the new text instead.
func (a *Area) runBlame(fe *fileEditor) {
	if fe.closed {
		return
	}
	fe.blameGen++
	gen := fe.blameGen
	text := fe.ed.Text()
	shell.Go(a.s, func() (igit.Blame, error) { return a.b.Blame(fe.path, text) }, func(b igit.Blame, err error) {
		if fe.closed || gen != fe.blameGen || !a.blame[fe.path] {
			return
		}
		if err != nil {
			a.s.Toast("Annotate: "+err.Error(), shell.ToastError)
			a.SetBlameShown(fe.path, false)
			return
		}
		if fe.ed.Text() != text {
			a.runBlame(fe)
			return
		}
		fe.blameRoot = b.Root
		fe.commits = map[string]igit.BlameCommit{}
		for _, c := range b.Commits {
			fe.commits[c.Hash] = c
		}
		fe.ed.SetBlame(blameEntries(b, lineCount(text)))
	})
}

// blameCommitAt is the commit annotated on a line, if any.
func (a *Area) blameCommitAt(fe *fileEditor, line int) (igit.BlameCommit, bool) {
	e, ok := fe.ed.BlameAt(line)
	if !ok {
		return igit.BlameCommit{}, false
	}
	if e.Uncommitted {
		return notCommitted, true
	}
	hash, _, _ := strings.Cut(e.Tooltip, "\n")
	c, ok := fe.commits[hash]
	return c, ok
}

// blameClick opens the clicked line's commit (lib/blameGutter.ts click).
func (a *Area) blameClick(fe *fileEditor, line int) {
	if c, ok := a.blameCommitAt(fe, line); ok {
		a.openBlameCommit(fe.blameRoot, fe.path, c)
	}
}

// gutterMenu is the gutter's context menu (useBlame.ts onContextMenu).
func (a *Area) gutterMenu(fe *fileEditor, line int) {
	label := "Annotate with Git Blame"
	if a.blame[fe.path] {
		label = "Close Annotations"
	}
	items := []shell.MenuItem{
		{Label: label, Run: func() { a.ToggleBlame(fe.path) }},
		{Label: "Show History", Run: func() { a.ShowHistory(fe.path) }},
	}
	if c, ok := a.blameCommitAt(fe, line); ok && !c.Uncommitted {
		items = append(items, shell.MenuItem{Separator: true},
			shell.MenuItem{Label: "Show Diff for " + short(c.Hash), Hint: c.Summary, Run: func() { a.openBlameCommit(fe.blameRoot, fe.path, c) }})
	}
	a.s.OpenMenu(items)
}
