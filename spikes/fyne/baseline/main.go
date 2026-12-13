// Command baseline is a Fyne shell with the layout of Flint's main window:
// activity bar, sidebar with a lazy file tree of the real project, tab bar, an
// editor area, a bottom panel and a status bar. It exists to compare startup,
// memory, binary size and file-tree scrolling with Flint today (see REPORT.md).
//
//	baseline [-scroll] [-step 250] [-interval 16ms] [project]
//
// With -scroll it expands the whole tree, scrolls it from top to bottom in
// programmatic steps and prints frame statistics as JSON on stdout, then quits.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// dirTree is a lazily read directory tree: a directory is listed the first
// time the widget asks for its children.
type dirTree struct {
	root string
	mu   sync.Mutex
	kids map[string][]string // uid (path relative to root) -> children uids
	dir  map[string]bool
}

func newDirTree(root string) *dirTree {
	return &dirTree{root: root, kids: map[string][]string{}, dir: map[string]bool{"": true}}
}

func (d *dirTree) children(uid string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if k, ok := d.kids[uid]; ok {
		return k
	}
	ents, err := os.ReadDir(filepath.Join(d.root, uid))
	if err != nil {
		d.kids[uid] = nil
		return nil
	}
	sort.Slice(ents, func(i, j int) bool {
		if ents[i].IsDir() != ents[j].IsDir() {
			return ents[i].IsDir()
		}
		return ents[i].Name() < ents[j].Name()
	})
	out := make([]string, 0, len(ents))
	for _, e := range ents {
		id := filepath.Join(uid, e.Name())
		d.dir[id] = e.IsDir()
		out = append(out, id)
	}
	d.kids[uid] = out
	return out
}

func (d *dirTree) isBranch(uid string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dir[uid]
}

// count returns the number of nodes below uid once everything is expanded.
func (d *dirTree) count(uid string) int {
	n := 0
	for _, c := range d.children(uid) {
		n++
		if d.isBranch(c) {
			n += d.count(c)
		}
	}
	return n
}

func main() {
	scroll := flag.Bool("scroll", false, "expand the whole tree, scroll it top to bottom, print frame statistics, quit")
	step := flag.Float64("step", 250, "scroll step in dp (with -scroll)")
	maxSteps := flag.Int("maxsteps", 0, "stop after this many steps (0: scroll to the end)")
	nosep := flag.Bool("nosep", false, "Tree.HideSeparators = true (Fyne's Tree otherwise keeps a separator object per row it has scrolled past)")
	flat := flag.Bool("list", false, "use a flat widget.List of every path instead of the lazy widget.Tree")
	interval := flag.Duration("interval", 16666666, "time between scroll steps (with -scroll)")
	flag.Parse()
	project := flag.Arg(0)
	if project == "" {
		out, err := exec.Command("go", "env", "GOROOT").Output()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		project = filepath.Join(strings.TrimSpace(string(out)), "src")
	}

	a := app.NewWithID("io.github.flint_ide.spike.baseline")
	w := a.NewWindow("Flint (Fyne baseline)")

	dt := newDirTree(project)
	tree := widget.NewTree(
		dt.children,
		dt.isBranch,
		func(branch bool) fyne.CanvasObject {
			return container.NewHBox(widget.NewIcon(theme.FileIcon()), widget.NewLabel("template name"))
		},
		func(uid widget.TreeNodeID, branch bool, o fyne.CanvasObject) {
			box := o.(*fyne.Container)
			icon := box.Objects[0].(*widget.Icon)
			if branch {
				icon.SetResource(theme.FolderIcon())
			} else {
				icon.SetResource(theme.FileIcon())
			}
			name := filepath.Base(uid)
			if uid == "" {
				name = filepath.Base(project)
			}
			box.Objects[1].(*widget.Label).SetText(name)
		},
	)

	tree.HideSeparators = *nosep

	editor := widget.NewMultiLineEntry()
	editor.TextStyle = fyne.TextStyle{Monospace: true}
	editor.SetText("// Select a file in the tree.\n")
	tabs := container.NewDocTabs(container.NewTabItem("welcome", editor))
	tree.OnSelected = func(uid widget.TreeNodeID) {
		if dt.isBranch(uid) {
			return
		}
		b, err := os.ReadFile(filepath.Join(project, uid))
		if err != nil {
			return
		}
		if len(b) > 200<<10 {
			b = b[:200<<10]
		}
		ed := widget.NewMultiLineEntry()
		ed.TextStyle = fyne.TextStyle{Monospace: true}
		ed.SetText(string(b))
		tabs.Append(container.NewTabItem(filepath.Base(uid), ed))
		tabs.SelectIndex(len(tabs.Items) - 1)
	}

	activity := container.NewVBox(
		widget.NewButtonWithIcon("", theme.FolderIcon(), nil),
		widget.NewButtonWithIcon("", theme.SearchIcon(), nil),
		widget.NewButtonWithIcon("", theme.ListIcon(), nil),
		widget.NewButtonWithIcon("", theme.ComputerIcon(), nil),
		layout.NewSpacer(),
		widget.NewButtonWithIcon("", theme.SettingsIcon(), nil),
	)
	var side fyne.CanvasObject = tree
	var list *widget.List
	var flatPaths []string
	if *flat {
		// Flat variant for B3: every path of the project, expanded, in a virtualized list.
		var walk func(uid string)
		walk = func(uid string) {
			for _, c := range dt.children(uid) {
				flatPaths = append(flatPaths, c)
				if dt.isBranch(c) {
					walk(c)
				}
			}
		}
		walk("")
		list = widget.NewList(
			func() int { return len(flatPaths) },
			func() fyne.CanvasObject {
				return container.NewHBox(widget.NewIcon(theme.FileIcon()), widget.NewLabel("template name"))
			},
			func(i widget.ListItemID, o fyne.CanvasObject) {
				box := o.(*fyne.Container)
				if dt.isBranch(flatPaths[i]) {
					box.Objects[0].(*widget.Icon).SetResource(theme.FolderIcon())
				} else {
					box.Objects[0].(*widget.Icon).SetResource(theme.FileIcon())
				}
				box.Objects[1].(*widget.Label).SetText(flatPaths[i])
			},
		)
		side = list
	}
	sidebar := container.NewBorder(widget.NewLabelWithStyle("EXPLORER", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), nil, nil, nil, side)
	bottom := container.NewAppTabs(
		container.NewTabItem("Terminal", widget.NewLabel("$ ")),
		container.NewTabItem("Problems", widget.NewLabel("No problems")),
		container.NewTabItem("Output", widget.NewLabel("")),
	)
	editorSide := container.NewVSplit(tabs, bottom)
	editorSide.SetOffset(0.75)
	main := container.NewHSplit(sidebar, editorSide)
	main.SetOffset(0.2)
	status := container.NewHBox(widget.NewLabel("main"), layout.NewSpacer(), widget.NewLabel("Go"), widget.NewLabel("UTF-8"), widget.NewLabel("Ln 1, Col 1"))
	w.SetContent(container.NewBorder(nil, status, activity, nil, main))
	w.Resize(fyne.NewSize(1400, 900))

	if *scroll {
		tmpl := container.NewHBox(widget.NewIcon(theme.FileIcon()), widget.NewLabel("template name"))
		rowH := tmpl.MinSize().Height + theme.Padding()
		if *flat {
			go runScroll(func() {}, list.ScrollToOffset, len(flatPaths), rowH, *step, *maxSteps, *interval)
		} else {
			go runScroll(tree.OpenAllBranches, tree.ScrollToOffset, dt.count(""), rowH, *step, *maxSteps, *interval)
		}
	}
	w.ShowAndRun()
}
