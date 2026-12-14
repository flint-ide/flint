//go:build !windows

// Command shelldemo puts the nativeui widgets together the way a native Flint
// window might: a file tree beside tabs of editors, a terminal below, on
// Flint's dark palette. It is a demo for looking at the kit by hand, not
// Flint: nothing here talks to Flint's backend, and files are never saved.
//
//	shelldemo [dir]
package main

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"github.com/creack/pty"

	"flint/nativeui/editor"
	"flint/nativeui/editor/syntax"
	"flint/nativeui/terminal"
	"flint/nativeui/terminal/vt"
	"flint/nativeui/theme"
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
	if err != nil {
		return nil, err
	}
	sort.SliceStable(ents, func(i, j int) bool {
		if ents[i].IsDir() != ents[j].IsDir() {
			return ents[i].IsDir()
		}
		return ents[i].Name() < ents[j].Name()
	})
	out := make([]tree.Node, 0, len(ents))
	for _, e := range ents {
		out = append(out, fsNode{filepath.Join(n.path, e.Name()), e.IsDir()})
	}
	return out, nil
}

// maxFile is the largest file the demo opens (the editor has no streaming).
const maxFile = 8 << 20

func main() {
	root, _ := os.Getwd()
	if len(os.Args) > 1 {
		root, _ = filepath.Abs(os.Args[1])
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
	// Font lookup by the theme's family names isn't done yet (see the README):
	// the UI uses the embedded Go font and the editor Go Mono.
	th.UIFont = []string{"Go"}
	uiShaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	face := editor.GoMono()
	edShaper := text.NewShaper(text.WithCollection(append(gofont.Collection(), face)))
	glyphs := editor.NewGlyphCache(face, 0)

	w := new(app.Window)
	w.Option(app.Title("Flint (native UI demo)"), app.Size(unit.Dp(1280), unit.Dp(800)))

	// Terminal: a shell in the opened folder.
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 12})
	if err != nil {
		return err
	}
	defer ptmx.Close()
	scr := vt.New(80, 12, ptmx, vt.Options{})
	defer scr.Close()
	go vt.Pump(ptmx, scr, vt.Throttle(8*time.Millisecond, w.Invalidate))
	term := &terminal.Terminal{Screen: scr, OnResize: func(c, r int) {
		_ = pty.Setsize(ptmx, &pty.Winsize{Cols: uint16(c), Rows: uint16(r)})
	}}

	// Editors, one per open tab.
	editors := map[string]*editor.Editor{}
	tabState := &tabs.State{}
	strip := &tabs.Strip{State: tabState}
	strip.OnClose = func(i int) {
		delete(editors, tabState.Tab(i).ID)
		tabState.Close(i)
	}
	open := func(path string) {
		if _, ok := editors[path]; !ok {
			st, err := os.Stat(path)
			if err != nil || st.Size() > maxFile {
				return
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return
			}
			var hl syntax.Highlighter = syntax.None{}
			if strings.HasSuffix(path, ".go") {
				hl = syntax.NewGo()
			}
			ed := editor.New(editor.Config{Theme: th, Face: face, Shaper: edShaper, Glyphs: glyphs, Highlighter: hl})
			ed.SetText(string(b))
			ed.Changed() // loading isn't an edit
			edfeat(ed)
			editors[path] = ed
		}
		tabState.Activate(tabState.Open(tabs.Tab{ID: path, Title: filepath.Base(path)}))
		editors[path].Focus()
	}

	tr := &tree.Tree{Model: tree.NewModel([]tree.Node{fsNode{root, true}})}
	tr.OnActivate = func(n tree.Node) {
		if f := n.(fsNode); !f.dir {
			open(f.path)
		}
	}
	tr.Model.Expand(0)
	if edfeatMode() != "" && len(os.Args) > 2 {
		open(os.Args[2])
	}

	side := &split.Split{Axis: layout.Horizontal, Ratio: 0.22, MinFirst: 140, MinSecond: 300}
	bottom := &split.Split{Axis: layout.Vertical, Ratio: 0.68, MinFirst: 120, MinSecond: 80}

	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			ops.Reset()
			gtx := app.NewContext(&ops, e)
			fill(gtx, th.Color("--bg"))
			side.Layout(gtx, th,
				func(gtx layout.Context) layout.Dimensions {
					fill(gtx, th.Color("--bg-sidebar"))
					return tr.Layout(gtx, th, uiShaper)
				},
				func(gtx layout.Context) layout.Dimensions {
					return bottom.Layout(gtx, th,
						func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return strip.Layout(gtx, th, uiShaper)
								}),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									fill(gtx, th.Color("--bg-editor"))
									if i := tabState.Active(); i >= 0 && i < tabState.Len() {
										id := tabState.Tab(i).ID
										if ed := editors[id]; ed != nil {
											if l := ed.VimModeLabel(); l != "" {
												return vimStatus(gtx, th, uiShaper, ed, l)
											}
											dims := ed.Layout(gtx)
											if ed.Changed() {
												tabState.SetDirty(id, true)
											}
											return dims
										}
									}
									return layout.Dimensions{Size: gtx.Constraints.Max}
								}))
						},
						func(gtx layout.Context) layout.Dimensions {
							return term.Layout(gtx, th)
						})
				})
			e.Frame(gtx.Ops)
		}
	}
}

func fill(gtx layout.Context, c color.NRGBA) {
	defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}
