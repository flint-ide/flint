package git

import (
	"image"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"

	igit "flint/internal/git"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The web UI's two git forms, drawn as a card at the top of the Commit
// panel instead of a modal: "Stash Changes" (StashSection.tsx StashDialog)
// and "New worktree" (components/git/NewWorktreeForm.tsx).

func (p *panel) openStash() {
	p.wt = nil
	p.stash = &stashForm{focus: true}
}

func (p *panel) closeStash() { p.stash = nil }

func (p *panel) openWorktree(root string, branches []igit.Branch, current string) {
	p.stash = nil
	f := &worktreeForm{root: root, branches: branches, focus: true}
	f.mode.Value = "new"
	f.base.Value = current
	f.then.Value = afterWindow
	p.wt = f
}

// card draws a form's frame with its title and a close button.
func (p *panel) card(gtx C, title string, closeBtn *controls.IconButton, body layout.Widget) D {
	k := p.kit
	return layout.Inset{Left: 8, Right: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
		m := shell.Record(gtx, func(gtx C) D {
			return layout.UniformInset(10).Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D {
								return k.Text(gtx, title, controls.TextStyle{Size: 14, Weight: font.SemiBold})
							}),
							layout.Rigid(func(gtx C) D {
								return closeBtn.Layout(gtx, k, controls.IconButtonProps{Icon: "close", Variant: controls.Ghost, Size: controls.SM})
							}))
					}),
					layout.Rigid(layout.Spacer{Height: 6}.Layout),
					layout.Rigid(body))
			})
		})
		sz := image.Pt(gtx.Constraints.Max.X, m.Dims.Size.Y)
		shell.Card(gtx, p.a.s.Color("--bg-raised"), p.a.s.Color("--border"), func(gtx C) D {
			m.Call.Add(gtx.Ops)
			return D{Size: sz}
		})
		return D{Size: sz}
	})
}

// stashForm is "Stash Changes": an optional message and whether untracked
// files go too.
type stashForm struct {
	msg       controls.Input
	untracked controls.Checkbox
	close     controls.IconButton
	cancel    controls.Button
	ok        controls.Button
	focus     bool
}

func (f *stashForm) layout(gtx C, p *panel) D {
	a := p.a
	k := p.kit
	if f.close.Clicked() || f.cancel.Clicked() || f.msg.Cancelled() {
		p.closeStash()
		return D{}
	}
	submit := f.ok.Clicked()
	if _, ok := f.msg.Submitted(); ok {
		submit = true
	}
	if submit && !a.stashBusy {
		a.StashChanges(f.msg.Text(), f.untracked.Checked)
	}
	if f.focus {
		f.focus = false
		f.msg.Focus(gtx)
	}
	label := "Stash"
	if a.stashBusy {
		label = "Stashing…"
	}
	return p.card(gtx, "Stash Changes", &f.close, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return f.msg.Layout(gtx, k, controls.InputProps{Size: controls.SM, Label: "Message", Placeholder: "Optional"})
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(func(gtx C) D {
				return f.untracked.Layout(gtx, k, controls.CheckboxProps{Label: "Include untracked files"})
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(func(gtx C) D {
				return layout.E.Layout(gtx, func(gtx C) D {
					return layout.Flex{}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return f.cancel.Layout(gtx, k, controls.ButtonProps{Label: "Cancel", Variant: controls.Plain, Size: controls.SM})
						}),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(func(gtx C) D {
							return f.ok.Layout(gtx, k, controls.ButtonProps{Label: label, Variant: controls.Primary, Size: controls.SM, Disabled: a.stashBusy})
						}))
				})
			}))
	})
}

// worktreeForm is "New worktree": a new or an existing branch, the folder
// (suggested next to the main checkout until edited) and what to do then.
type worktreeForm struct {
	root     string
	branches []igit.Branch

	mode     controls.Segment
	branch   controls.Input
	base     controls.Select
	existing controls.Select
	path     controls.Input
	then     controls.Select
	close    controls.IconButton
	back     controls.Button
	create   controls.Button

	focus       bool
	pathTouched bool
	busy        bool
	err         string
	suggestGen  int
	timer       *time.Timer
}

// branchName is the branch the form creates the worktree for.
func (f *worktreeForm) branchName() string {
	if f.mode.Value == "existing" {
		return f.existing.Value
	}
	return strings.TrimSpace(f.branch.Text())
}

// suggest asks for the default folder of the branch after 150 ms, while the
// folder was not edited.
func (f *worktreeForm) suggest(a *Area) {
	branch := f.branchName()
	if f.pathTouched || branch == "" {
		return
	}
	f.suggestGen++
	gen := f.suggestGen
	if f.timer != nil {
		f.timer.Stop()
	}
	root := f.root
	f.timer = time.AfterFunc(150*time.Millisecond, func() {
		shell.Go(a.s, func() (string, error) { return a.b.DefaultWorktreePath(root, branch) }, func(path string, err error) {
			if err == nil && gen == f.suggestGen && !f.pathTouched {
				f.path.SetText(path)
			}
		})
	})
}

func (f *worktreeForm) layout(gtx C, p *panel) D {
	a := p.a
	k := p.kit
	if f.close.Clicked() || f.branch.Cancelled() || f.path.Cancelled() {
		p.wt = nil
		return D{}
	}
	if f.back.Clicked() {
		p.wt = nil
		a.ShowBranches()
		return D{}
	}
	if f.mode.Changed() || f.branch.Changed() || f.existing.Changed() {
		f.suggest(a)
	}
	if f.path.Changed() {
		f.pathTouched = true
	}
	var free []controls.Option
	var local []controls.Option
	for _, b := range f.branches {
		if b.Remote {
			continue
		}
		hint := ""
		if b.Current {
			hint = "current"
		}
		local = append(local, controls.Option{Value: b.Name, Label: b.Name, Hint: hint})
		if b.Worktree == "" {
			free = append(free, controls.Option{Value: b.Name, Label: b.Name, Hint: b.Track})
		}
	}
	isNew := f.mode.Value != "existing"
	branch := f.branchName()
	path := f.path.Text()
	canCreate := !f.busy && branch != "" && path != ""
	submit := f.create.Clicked()
	if _, ok := f.branch.Submitted(); ok {
		submit = true
	}
	if _, ok := f.path.Submitted(); ok {
		submit = true
	}
	if submit && canCreate {
		f.busy, f.err = true, ""
		a.AddWorktree(f.root, path, branch, isNew, f.base.Value, f.then.Value, func(err error) {
			f.busy = false
			if err != nil {
				f.err = err.Error()
				return
			}
			if p.wt == f {
				p.wt = nil
			}
		})
	}
	if f.focus {
		f.focus = false
		f.branch.Focus(gtx)
	}
	createLabel := "Create worktree"
	if f.busy {
		createLabel = "Creating…"
	}
	gap := layout.Rigid(layout.Spacer{Height: 8}.Layout)
	return p.card(gtx, "New worktree", &f.close, func(gtx C) D {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx C) D {
				return f.mode.Layout(gtx, k, controls.SegmentProps{Size: controls.SegSM, Options: []controls.SegmentOption{
					{Value: "new", Label: "New branch"},
					{Value: "existing", Label: "Existing branch", Disabled: len(free) == 0},
				}})
			}),
			gap,
		}
		if isNew {
			children = append(children,
				layout.Rigid(func(gtx C) D {
					return f.branch.Layout(gtx, k, controls.InputProps{Size: controls.SM, Label: "Branch", Placeholder: "agent/feature-x"})
				}),
				gap,
				layout.Rigid(func(gtx C) D { return p.fieldLabel(gtx, "From") }),
				layout.Rigid(func(gtx C) D {
					return f.base.Layout(gtx, k, controls.SelectProps{Options: local, Size: controls.SM, Block: true})
				}))
		} else {
			children = append(children,
				layout.Rigid(func(gtx C) D { return p.fieldLabel(gtx, "Branch") }),
				layout.Rigid(func(gtx C) D {
					return f.existing.Layout(gtx, k, controls.SelectProps{Options: free, Placeholder: "Pick a branch", Size: controls.SM, Block: true})
				}))
		}
		children = append(children, gap,
			layout.Rigid(func(gtx C) D {
				return f.path.Layout(gtx, k, controls.InputProps{Size: controls.SM, Label: "Folder"})
			}),
			gap,
			layout.Rigid(func(gtx C) D { return p.fieldLabel(gtx, "Then") }),
			layout.Rigid(func(gtx C) D {
				return f.then.Layout(gtx, k, controls.SelectProps{Size: controls.SM, Block: true, Options: []controls.Option{
					{Value: afterWindow, Label: "Open in a new window"},
					{Value: afterSwitch, Label: "Switch this window to it"},
				}})
			}))
		if f.err != "" {
			children = append(children, gap, layout.Rigid(func(gtx C) D {
				return k.Text(gtx, f.err, controls.TextStyle{Size: 12, Color: k.C("--danger"), Wrap: true})
			}))
		}
		children = append(children, gap, layout.Rigid(func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return f.back.Layout(gtx, k, controls.ButtonProps{Label: "Back", Variant: controls.Plain, Size: controls.SM})
				}),
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				layout.Rigid(func(gtx C) D {
					return f.create.Layout(gtx, k, controls.ButtonProps{Label: createLabel, Variant: controls.Primary, Size: controls.SM, Disabled: !canCreate})
				}))
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (p *panel) fieldLabel(gtx C, s string) D {
	return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D {
		return p.kit.Text(gtx, s, controls.TextStyle{Size: unit.Sp(14), Weight: font.Medium})
	})
}
