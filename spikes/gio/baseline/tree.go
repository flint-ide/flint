package main

import (
	"os"
	"path/filepath"
	"sort"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"golang.org/x/exp/shiny/materialdesign/icons"
)

// Tree is a virtualized, lazily expanded file tree. Gio has no tree widget, so
// the tree is a flat slice of the rows that are currently visible (a node's
// children are inserted after it when it is opened and removed when it is
// closed), drawn by a widget.List / layout.List, which lays out only the rows
// inside the viewport. A directory is read the first time it is opened.
type Tree struct {
	root     string
	rows     []*node
	list     widget.List
	selected *node
	rowH     unit.Dp
	onFile   func(path string)

	folder, file, open, closed *widget.Icon
}

type node struct {
	name, path string
	depth      int
	dir, open  bool
	click      widget.Clickable
}

func NewTree(root string, rowH unit.Dp, onFile func(string)) *Tree {
	t := &Tree{root: root, rowH: rowH, onFile: onFile}
	t.list.List.Axis = layout.Vertical
	t.folder, _ = widget.NewIcon(icons.FileFolder)
	t.file, _ = widget.NewIcon(icons.EditorInsertDriveFile)
	t.open, _ = widget.NewIcon(icons.NavigationExpandMore)
	t.closed, _ = widget.NewIcon(icons.NavigationChevronRight)
	t.rows = t.children(&node{path: root, depth: -1})
	return t
}

// children reads a directory: folders first, then files, each sorted by name.
func (t *Tree) children(parent *node) []*node {
	ents, err := os.ReadDir(parent.path)
	if err != nil {
		return nil
	}
	sort.Slice(ents, func(i, j int) bool {
		if ents[i].IsDir() != ents[j].IsDir() {
			return ents[i].IsDir()
		}
		return ents[i].Name() < ents[j].Name()
	})
	out := make([]*node, len(ents))
	for i, e := range ents {
		out[i] = &node{name: e.Name(), path: filepath.Join(parent.path, e.Name()), depth: parent.depth + 1, dir: e.IsDir()}
	}
	return out
}

func (t *Tree) toggle(i int) {
	n := t.rows[i]
	if !n.dir {
		return
	}
	if n.open { // close: drop the contiguous rows deeper than n
		j := i + 1
		for j < len(t.rows) && t.rows[j].depth > n.depth {
			j++
		}
		t.rows = append(t.rows[:i+1], t.rows[j:]...)
		n.open = false
		return
	}
	kids := t.children(n)
	t.rows = append(t.rows[:i+1], append(kids, t.rows[i+1:]...)...)
	n.open = true
}

// ExpandAll opens every directory (used by the benchmark: a 13k-row tree).
func (t *Tree) ExpandAll() {
	var walk func(parent *node) []*node
	walk = func(parent *node) []*node {
		var out []*node
		for _, c := range t.children(parent) {
			out = append(out, c)
			if c.dir {
				c.open = true
				out = append(out, walk(c)...)
			}
		}
		return out
	}
	t.rows = walk(&node{path: t.root, depth: -1})
}

func (t *Tree) Layout(gtx layout.Context, th *material.Theme) layout.Dimensions {
	click := -1
	rowH := gtx.Dp(t.rowH)
	dims := material.List(th, &t.list).Layout(gtx, len(t.rows), func(gtx layout.Context, i int) layout.Dimensions {
		n := t.rows[i]
		gtx.Constraints.Min = gtx.Constraints.Max
		gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = rowH, rowH
		if n.click.Clicked(gtx) {
			click = i
		}
		return n.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			switch {
			case n == t.selected:
				fill(gtx, rgb(0x094771), gtx.Constraints.Max)
			case n.click.Hovered():
				fill(gtx, rgb(0x2a2d2e), gtx.Constraints.Max)
			}
			return layout.Inset{Left: unit.Dp(4 + 12*n.depth)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						ic := t.closed
						if n.open {
							ic = t.open
						}
						if !n.dir {
							return layout.Spacer{Width: 16}.Layout(gtx)
						}
						return sized(gtx, 16, func(gtx layout.Context) layout.Dimensions { return ic.Layout(gtx, th.Palette.ContrastFg) })
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						ic := t.file
						if n.dir {
							ic = t.folder
						}
						return sized(gtx, 16, func(gtx layout.Context) layout.Dimensions { return ic.Layout(gtx, rgb(0xc5a05a)) })
					}),
					layout.Rigid(layout.Spacer{Width: 4}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Label(th, 13, n.name)
						l.Color = th.Palette.Fg
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
				)
			})
		})
	})
	if click >= 0 {
		gtx.Execute(op.InvalidateCmd{}) // the rows change after this frame was laid out: draw another one at once
		n := t.rows[click]
		t.selected = n
		if n.dir {
			t.toggle(click)
		} else if t.onFile != nil {
			t.onFile(n.path)
		}
	}
	return dims
}
