// Command demo shows the widgets (split, tree, tabs) with the built-in dark
// palette on a directory: demo [dir]. It exists to try the widgets by hand;
// the tests don't need a window.
package main

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sort"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"

	"flint/nativeui/theme"
	"flint/nativeui/widgets/internal/draw"
	"flint/nativeui/widgets/split"
	"flint/nativeui/widgets/tabs"
	"flint/nativeui/widgets/tree"
)

type fsNode struct {
	path string
	dir  bool
}

func (n fsNode) Name() string { return filepath.Base(n.path) }
func (n fsNode) IsDir() bool  { return n.dir }
func (n fsNode) Children() ([]tree.Node, error) {
	ents, err := os.ReadDir(n.path)
	sort.Slice(ents, func(i, j int) bool {
		if ents[i].IsDir() != ents[j].IsDir() {
			return ents[i].IsDir()
		}
		return ents[i].Name() < ents[j].Name()
	})
	out := make([]tree.Node, len(ents))
	for i, e := range ents {
		out[i] = fsNode{filepath.Join(n.path, e.Name()), e.IsDir()}
	}
	return out, err
}

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	go func() {
		if err := run(root); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}()
	app.Main()
}

func run(root string) error {
	th := theme.Default(true)
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	// The theme's families aren't installed here: ask for the embedded Go font.
	th.UIFont = []string{"Go"}

	tabState := &tabs.State{}
	strip := &tabs.Strip{State: tabState}
	tr := &tree.Tree{Model: tree.NewModel([]tree.Node{fsNode{root, true}})}
	tr.OnActivate = func(n tree.Node) {
		tabState.Open(tabs.Tab{ID: n.(fsNode).path, Title: n.Name(), Dirty: len(n.Name())%3 == 0})
	}
	sp := &split.Split{Axis: layout.Horizontal, Ratio: 0.25, MinFirst: 120, MinSecond: 200}

	w := new(app.Window)
	w.Option(app.Title("nativeui widgets demo"), app.Size(unit.Dp(1000), unit.Dp(650)))
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			ops.Reset()
			gtx := app.NewContext(&ops, e)
			draw.Fill(gtx, th.Color("--bg"), image.Rectangle{Max: gtx.Constraints.Max})
			sp.Layout(gtx, th,
				func(gtx layout.Context) layout.Dimensions { return tr.Layout(gtx, th, shaper) },
				func(gtx layout.Context) layout.Dimensions {
					strip.Layout(gtx, th, shaper)
					return layout.Dimensions{Size: gtx.Constraints.Max}
				})
			e.Frame(gtx.Ops)
		}
	}
}
