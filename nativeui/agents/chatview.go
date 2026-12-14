package agents

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	as "flint/internal/agentsession"
	"flint/nativeui/files"
	"flint/nativeui/markdown"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The chat tab (components/agent/AgentChat.tsx and ChatItems.tsx): header,
// budget warning, plan, transcript, changed files and the message box.

const maxChangedFiles = 6

type chatView struct {
	a *Area
	c *session

	list     widget.List
	items    map[*Item]*itemView
	editor   widget.Editor
	focusReq bool

	thinking   controls.Checkbox
	policyBtn  controls.Button
	policyMenu controls.Menu
	btns       buttons
	clicks     clicks
	tips       tips
	attach     []controls.Badge
	slash      slashState
	mention    mentionState
}

// itemView is what a transcript item keeps between frames.
type itemView struct {
	md      *markdown.View
	version int
	open    bool // a tool call's details
	head    widget.Clickable
	options buttons
}

func newChatView(a *Area, c *session) *chatView {
	v := &chatView{a: a, c: c, items: map[*Item]*itemView{}, btns: buttons{}, clicks: clicks{}, tips: tips{}}
	v.list.Axis = layout.Vertical
	v.list.ScrollToEnd = true // follows the stream once at the end (ChatTranscript follow)
	v.focusReq = true
	return v
}

func (v *chatView) draft() string         { return v.editor.Text() }
func (v *chatView) setDraft(s string)     { v.editor.SetText(s) }
func (v *chatView) Focus()                { v.focusReq = true; v.a.s.Invalidate() }
func (v *chatView) RequestClose(f func()) { v.c.requestClose(f) }
func (v *chatView) Dispose()              { v.c.dispose() }

// SetActive: a chat shown is seen; a settled one is drawn again.
func (v *chatView) SetActive(active bool) {
	if !active {
		return
	}
	id := v.c.info.ID
	v.a.unseen = deleteString(v.a.unseen, id)
	v.a.unsettle(id)
}

func deleteString(list []string, s string) []string {
	out := list[:0]
	for _, x := range list {
		if x != s {
			out = append(out, x)
		}
	}
	return out
}

// root is the workspace folder the chat's paths are shown relative to.
func (v *chatView) root() string {
	ws := v.a.s.Workspace()
	if r := shell.RootOf(ws.Roots, v.c.info.Cwd); r != "" {
		return r
	}
	return v.c.info.Cwd
}

func relPath(path, root string) string {
	if root != "" && strings.HasPrefix(path, root+"/") {
		return path[len(root)+1:]
	}
	return path
}

// attachmentLabel: "a.go", "a.go:3-7" (AgentChat.tsx label).
func attachmentLabel(at as.Attachment, root string) string {
	rel := relPath(at.Path, root)
	if at.StartLine == 0 {
		return rel
	}
	s := fmt.Sprintf("%s:%d", rel, at.StartLine)
	if at.EndLine != 0 && at.EndLine != at.StartLine {
		s += fmt.Sprintf("-%d", at.EndLine)
	}
	return s
}

func (v *chatView) openFile(path string) {
	v.a.s.Bus.Publish(files.OpenFileRequest{Path: path})
}

func (v *chatView) onLink(l markdown.Link) {
	switch l.Kind {
	case markdown.LinkExternal:
		href := l.Href
		go func() {
			if err := v.a.b.OpenURL(href); err != nil {
				v.a.s.Toast(err.Error(), shell.ToastError)
			}
		}()
	default:
		if l.Path != "" {
			v.openFile(l.Path)
		}
	}
}

// Layout draws the chat.
func (v *chatView) Layout(gtx C) D {
	a := v.a
	shell.FillMax(gtx, a.kit.C("--bg-editor"))
	ch := &v.c.chat
	// The pickers of the input follow the draft and the caret.
	v.refreshPopups(gtx.Focused(&v.editor))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(v.layoutHeader),
		layout.Rigid(v.layoutBudget),
		layout.Rigid(v.layoutPlan),
		layout.Flexed(1, v.layoutTranscript),
		layout.Rigid(func(gtx C) D {
			if ch.Busy {
				return D{}
			}
			return v.layoutChanged(gtx)
		}),
		layout.Rigid(v.layoutPopups),
		layout.Rigid(v.layoutComposer),
	)
}

func (v *chatView) layoutHeader(gtx C) D {
	a, c := v.a, v.c
	totals := c.chat.Totals
	d := layout.Inset{Left: 12, Right: 8, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return spread(gtx, func(gtx C) D {
			return row(gtx, 8,
				func(gtx C) D { return a.bold(gtx, c.info.Agent) },
				func(gtx C) D {
					if c.info.Model == "" {
						return D{}
					}
					return a.muted(gtx, c.info.Model)
				},
				func(gtx C) D {
					p := a.chatProfile(c)
					sum := ProfileSummary(p)
					if sum == "" {
						return D{}
					}
					var b controls.Badge
					return v.tips.get("profile").Layout(gtx, a.kit, controls.TooltipProps{Text: ProfileDetails(p), Below: true},
						func(gtx C) D {
							return b.Layout(gtx, a.kit, controls.BadgeProps{Text: sum, Style: controls.BadgeLightBorder})
						})
				},
				func(gtx C) D {
					if c.info.Sandbox == nil {
						return D{}
					}
					var b controls.Badge
					return b.Layout(gtx, a.kit, controls.BadgeProps{Text: "sandboxed", Style: controls.BadgeLightBorder})
				},
				func(gtx C) D {
					if !totals.HasUsage() {
						return D{}
					}
					s := FormatTokens(float64(totals.InputTokens)) + " in / " + FormatTokens(float64(totals.OutputTokens)) + " out"
					if totals.CostUSD > 0 {
						s += "  " + FormatCost(totals.CostUSD)
					}
					return v.tips.get("usage").Layout(gtx, a.kit, controls.TooltipProps{Text: totals.Tooltip(), Below: true},
						func(gtx C) D { return a.muted(gtx, s) })
				},
			)
		}, func(gtx C) D {
			return row(gtx, 8,
				func(gtx C) D {
					return v.thinking.Layout(gtx, a.kit, controls.CheckboxProps{Label: "thinking"})
				},
				v.layoutPolicy,
			)
		})
	})
	shell.Fill(gtx, a.kit.C("--border"), image.Rect(0, d.Size.Y-1, d.Size.X, d.Size.Y))
	return d
}

// layoutPolicy is what the agent may do without asking (AgentChat.tsx
// PolicyToggle).
func (v *chatView) layoutPolicy(gtx C) D {
	a := v.a
	p := a.policy
	if p == nil {
		return D{}
	}
	summary := "ask: all"
	switch {
	case p.AutoApproveAll:
		summary = "auto: all"
	case p.AutoApproveEdits:
		summary = "auto: edits"
	}
	d, ok := a.btn(gtx, &v.policyBtn, summary, controls.Ghost, false)
	if ok {
		v.policyMenu.Toggle()
	}
	set := func(f func(*as.Policy)) func() {
		return func() {
			if a.policy == nil {
				return
			}
			np := *a.policy
			f(&np)
			a.SetPolicy(np)
		}
	}
	v.policyMenu.Layout(gtx, a.kit, d.Size, controls.MenuProps{Align: controls.AlignEnd, MinWidth: 260, Entries: []controls.Entry{
		controls.Section("Without asking, the agent may…"),
		{Label: "Edit files in the folder", Checked: p.AutoApproveEdits, OnSelect: set(func(p *as.Policy) { p.AutoApproveEdits = !p.AutoApproveEdits })},
		{Label: "Read and search the folder", Checked: p.AutoApproveReads, OnSelect: set(func(p *as.Policy) { p.AutoApproveReads = !p.AutoApproveReads })},
		controls.Separator(),
		{Label: "Do everything (commands too)", Danger: true, Checked: p.AutoApproveAll, OnSelect: set(func(p *as.Policy) { p.AutoApproveAll = !p.AutoApproveAll })},
	}})
	return d
}

// layoutBudget is the chat's spent budgets (BudgetWarning.tsx).
func (v *chatView) layoutBudget(gtx C) D {
	a, c := v.a, v.c
	b := c.budget
	if b == nil || len(b.Alerts) == 0 {
		return D{}
	}
	paused := IsPaused(b.Alerts, b.Pause)
	if !paused && c.dismissed == alertsKey(b.Alerts) {
		return D{}
	}
	var texts []string
	for _, al := range b.Alerts {
		texts = append(texts, AlertText(al, ""))
	}
	msg := strings.Join(texts, " · ")
	tone := "--warn"
	if paused {
		msg += " — new turns are paused."
		tone = "--danger"
	}
	return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return box(gtx, a.kit.C("--bg-raised"), a.kit.C(tone), 8, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return a.wrapped(gtx, msg, tone, 13) }),
				layout.Rigid(func(gtx C) D {
					return row(gtx, 4,
						func(gtx C) D {
							if !paused {
								return D{}
							}
							d, ok := a.btn(gtx, v.btns.get("continue"), "Continue anyway", controls.Plain, false)
							if ok {
								a.ContinueOverBudget(c.info.ID)
							}
							return d
						},
						func(gtx C) D {
							d, ok := a.btn(gtx, v.btns.get("usage"), "Usage", controls.Ghost, false)
							if ok {
								a.s.ShowPanel(PanelUsage)
							}
							return d
						},
						func(gtx C) D {
							if paused {
								return D{}
							}
							d, ok := a.btn(gtx, v.btns.get("dismiss"), "Dismiss", controls.Ghost, false)
							if ok {
								c.dismissed = alertsKey(b.Alerts)
							}
							return d
						})
				}))
		})
	})
}

// layoutPlan is the agent's current plan (ChatPlan).
func (v *chatView) layoutPlan(gtx C) D {
	a := v.a
	plan := v.c.chat.Plan
	if len(plan) == 0 {
		return D{}
	}
	return layout.Inset{Left: 12, Right: 12, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
		ws := make([]layout.Widget, 0, len(plan))
		for _, e := range plan {
			mark, col := "○", "--fg-muted"
			switch e.Status {
			case "completed":
				mark, col = "✓", "--ok"
			case "in_progress":
				mark, col = "●", "--accent"
			}
			ws = append(ws, func(gtx C) D {
				return row(gtx, 6,
					func(gtx C) D {
						if mark == "✓" { // the UI font has no check mark
							return a.kit.Icon(gtx, "check", 12, a.kit.C(col))
						}
						return a.text(gtx, mark, col, controls.TextStyle{Size: 12})
					},
					func(gtx C) D {
						fg := "--fg"
						if e.Status == "completed" {
							fg = "--fg-muted"
						}
						return a.text(gtx, e.Content, fg, controls.TextStyle{Size: 12})
					})
			})
		}
		return column(gtx, 2, ws...)
	})
}

// transcriptRow is one row of the transcript list.
type transcriptRow struct {
	item   *Item
	notice string // a placeholder or divider line instead of an item
	work   bool   // the working indicator
}

func (v *chatView) rows() []transcriptRow {
	c := v.c
	ch := &c.chat
	agent := c.info.Agent
	var out []transcriptRow
	switch {
	case len(ch.Items) == 0 && c.dormant:
		out = append(out, transcriptRow{notice: "An earlier conversation with " + agent + " in " + ProjectName(v.root()) +
			": its messages are not shown here, but " + agent + " remembers them and picks the conversation up with your next message."})
	case len(ch.Items) == 0:
		folder := ProjectName(v.root())
		out = append(out, transcriptRow{notice: "Ask " + agent + " anything about " + folder +
			". Edits are applied directly; review them in the Commit panel (" + v.a.s.FormatKeys("Mod+K") + ")."})
	case c.shortened != "":
		out = append(out, transcriptRow{notice: ShortenedNotice(c.shortened, agent)})
	}
	show := v.thinking.Checked
	for _, it := range ch.Items {
		if it.Type == ItemThought && !show {
			continue
		}
		if it.Type == ItemEnd && UsageLine(it.Usage, it.StopReason) == "" {
			continue
		}
		out = append(out, transcriptRow{item: it})
	}
	if c.dormant && len(ch.Items) > 0 {
		out = append(out, transcriptRow{notice: "Restored after restart — " + agent + " picks the conversation up with your next message."})
	}
	if ch.Busy {
		out = append(out, transcriptRow{work: true})
	}
	return out
}

func (v *chatView) layoutTranscript(gtx C) D {
	a := v.a
	rows := v.rows()
	// Forget views of items that are gone (never: items only grow; but a
	// hidden thought keeps its view).
	l := material.List(a.s.Mat, &v.list)
	return l.Layout(gtx, len(rows), func(gtx C, i int) D {
		r := rows[i]
		return layout.Inset{Left: 12, Right: 12, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			switch {
			case r.work:
				return row(gtx, 6,
					func(gtx C) D { return controls.Spinner{}.Layout(gtx, a.kit, 14) },
					func(gtx C) D { return a.muted(gtx, "working…") })
			case r.item == nil:
				return a.wrapped(gtx, r.notice, "--fg-muted", 13)
			}
			return v.layoutItem(gtx, r.item)
		})
	})
}

func (v *chatView) view(it *Item) *itemView {
	iv := v.items[it]
	if iv == nil {
		iv = &itemView{options: buttons{}}
		v.items[it] = iv
	}
	return iv
}

// markdownOf is the item's text as Markdown, re-read when it changed.
func (v *chatView) markdownOf(it *Item) *markdown.View {
	iv := v.view(it)
	if iv.md == nil {
		iv.md = markdown.New(markdown.Options{Compact: true, Embedded: true, Path: v.c.info.Cwd + "/", Roots: v.a.s.Workspace().Roots,
			OnLink: v.onLink, Invalidate: v.a.s.Invalidate})
		iv.version = -1
	}
	if iv.version != it.Version {
		iv.version = it.Version
		iv.md.SetSource(it.Text())
	}
	return iv.md
}

func (v *chatView) layoutMarkdown(gtx C, it *Item) D {
	return v.markdownOf(it).Layout(gtx, v.a.s.Theme, v.a.s.UIShaper)
}

func (v *chatView) layoutItem(gtx C, it *Item) D {
	a := v.a
	switch it.Type {
	case ItemUser:
		return box(gtx, a.kit.C("--bg-raised"), a.kit.C("--border"), 8, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return column(gtx, 4,
				func(gtx C) D {
					if it.From == "" {
						return D{}
					}
					return a.muted(gtx, "from "+it.From)
				},
				func(gtx C) D { return v.layoutMarkdown(gtx, it) },
				func(gtx C) D {
					if len(it.Attachments) == 0 {
						return D{}
					}
					root := v.root()
					var ws []layout.Widget
					for _, at := range it.Attachments {
						ws = append(ws, func(gtx C) D {
							var b controls.Badge
							return b.Layout(gtx, a.kit, controls.BadgeProps{Text: attachmentLabel(at, root), Style: controls.BadgeLightBorder})
						})
					}
					return row(gtx, 4, ws...)
				})
		})
	case ItemAssistant:
		return v.layoutMarkdown(gtx, it)
	case ItemThought:
		return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
			return column(gtx, 2,
				func(gtx C) D { return a.muted(gtx, "thinking") },
				func(gtx C) D { return v.layoutMarkdown(gtx, it) })
		})
	case ItemError:
		return a.wrapped(gtx, it.Text(), "--danger", 13)
	case ItemEnd:
		return layout.Center.Layout(gtx, func(gtx C) D { return a.muted(gtx, UsageLine(it.Usage, it.StopReason)) })
	case ItemTool:
		return v.layoutTool(gtx, it)
	case ItemPermission:
		return v.layoutPermission(gtx, it)
	}
	return D{}
}

// toolKindIcon is the icon of an ACP tool kind (ToolCall.tsx KIND_ICONS).
func toolKindIcon(kind string) string {
	switch kind {
	case "read":
		return "document"
	case "search":
		return "search"
	case "edit":
		return "pencil"
	case "delete":
		return "trash"
	case "move":
		return "updown"
	case "execute":
		return "terminal"
	case "fetch":
		return "download"
	case "think":
		return "sparkles"
	}
	return "tool"
}

// toolStatus is a tool call's status, unknown ones as pending (status.ts).
func toolStatus(s string) string {
	switch s {
	case "pending", "in_progress", "completed", "failed", "cancelled":
		return s
	}
	return "pending"
}

var toolStatusLabels = map[string]string{"pending": "pending", "in_progress": "running", "completed": "done", "failed": "failed", "cancelled": "cancelled"}

// layoutTool is one tool call as a compact row; a click shows its input,
// output and changed files (ChatItems.tsx ToolCallRow).
func (v *chatView) layoutTool(gtx C, it *Item) D {
	a := v.a
	iv := v.view(it)
	call := it.Call
	status := toolStatus(call.Status)
	details := call.Input != "" || call.Output != "" || len(call.Diffs) > 0
	if details && iv.head.Clicked(gtx) {
		iv.open = !iv.open
	}
	title := call.Title
	if title == "" {
		title = call.Kind
	}
	if title == "" {
		title = "tool"
	}
	root := v.root()
	head := func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return a.kit.Icon(gtx, toolKindIcon(call.Kind), 14, a.kit.C("--fg-muted")) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Flexed(1, func(gtx C) D {
				return a.text(gtx, title, "--fg", controls.TextStyle{Size: 12, Mono: true})
			}),
			layout.Rigid(func(gtx C) D {
				label := toolStatusLabels[status]
				switch {
				case toolRunning(status) && v.c.chat.Busy:
					return controls.Spinner{}.Layout(gtx, a.kit, 14)
				case status == "completed":
					return a.text(gtx, label, "--ok", controls.TextStyle{Size: 11})
				case status == "failed":
					return a.text(gtx, label, "--danger", controls.TextStyle{Size: 11})
				}
				return a.muted(gtx, label)
			}),
		)
	}
	var paths []string
	for _, d := range call.Diffs {
		paths = append(paths, d.Path)
	}
	if len(paths) == 0 {
		paths = call.Paths
	}
	if len(paths) > 4 {
		paths = paths[:4]
	}
	return box(gtx, color.NRGBA{}, a.kit.C("--border"), 6, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return column(gtx, 4,
			func(gtx C) D {
				if !details {
					return head(gtx)
				}
				return a.clickable(gtx, &iv.head, head)
			},
			func(gtx C) D {
				if len(paths) == 0 || iv.open && len(call.Diffs) == 0 {
					return D{}
				}
				return v.fileLinks(gtx, "tool:"+call.ID, paths, root)
			},
			func(gtx C) D {
				if !iv.open {
					return D{}
				}
				return column(gtx, 4,
					func(gtx C) D {
						if call.Input == "" || len(call.Diffs) > 0 {
							return D{}
						}
						return v.pre(gtx, call.Input, "--fg")
					},
					func(gtx C) D {
						if call.Output == "" {
							return D{}
						}
						return v.pre(gtx, call.Output, "--fg-muted")
					})
			})
	})
}

// maxPreLines bounds a tool's input or output shown in the transcript.
const maxPreLines = 40

// pre is a tool's raw input or output (ToolCallOutput).
func (v *chatView) pre(gtx C, s, colorVar string) D {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > maxPreLines {
		lines = append(lines[:maxPreLines], fmt.Sprintf("… %d more lines", len(lines)-maxPreLines))
	}
	return box(gtx, v.a.kit.C("--bg-raised"), color.NRGBA{}, 6, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return v.a.text(gtx, strings.Join(lines, "\n"), colorVar, controls.TextStyle{Size: 12, Mono: true, Wrap: true})
	})
}

// fileLinks are paths shown relative to the chat's folder; a click opens
// the file (ChatFileLink).
func (v *chatView) fileLinks(gtx C, key string, paths []string, root string) D {
	a := v.a
	var ws []layout.Widget
	for _, p := range paths {
		cl := v.clicks.get(key + "\x00" + p)
		if cl.Clicked(gtx) {
			v.openFile(p)
		}
		ws = append(ws, func(gtx C) D {
			return a.clickable(gtx, cl, func(gtx C) D {
				return a.text(gtx, relPath(p, root), "--accent", controls.TextStyle{Size: 12, Mono: true})
			})
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, flexRigid(ws)...)
}

func flexRigid(ws []layout.Widget) []layout.FlexChild {
	out := make([]layout.FlexChild, len(ws))
	for i, w := range ws {
		out[i] = layout.Rigid(w)
	}
	return out
}

// permissionVariant: allow once is the primary button, other allows plain,
// rejections destructive (ChatPermission.tsx variantOf).
func permissionVariant(kind string) controls.Variant {
	switch {
	case !strings.HasPrefix(kind, "allow"):
		return controls.Danger
	case kind == "allow_once":
		return controls.Primary
	}
	return controls.Plain
}

// layoutPermission is a question from the agent with its options; a
// settled one shows the answer (ChatPermission).
func (v *chatView) layoutPermission(gtx C, it *Item) D {
	a := v.a
	iv := v.view(it)
	req := it.Request
	title := req.ToolCall.Title
	if title == "" {
		title = "The agent wants to continue"
	}
	return box(gtx, a.kit.C("--bg-raised"), a.kit.C("--accent"), 8, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return column(gtx, 6,
			func(gtx C) D {
				return row(gtx, 6,
					func(gtx C) D { return a.kit.Icon(gtx, toolKindIcon(req.ToolCall.Kind), 14, a.kit.C("--fg-muted")) },
					func(gtx C) D {
						return a.text(gtx, title, "--fg", controls.TextStyle{Weight: font.SemiBold, Wrap: true})
					})
			},
			func(gtx C) D {
				if req.ToolCall.Input == "" {
					return D{}
				}
				return v.pre(gtx, req.ToolCall.Input, "--fg")
			},
			func(gtx C) D {
				if it.Settled {
					ans := it.Answer
					if ans == "" {
						ans = "Cancelled"
					}
					return a.muted(gtx, ans)
				}
				var ws []layout.Widget
				for _, o := range req.Options {
					b := iv.options.get(o.ID)
					ws = append(ws, func(gtx C) D {
						d, ok := a.btn(gtx, b, o.Name, permissionVariant(o.Kind), false)
						if ok {
							a.Respond(v.c.info.ID, req.ID, o.ID, o.Name)
						}
						return d
					})
				}
				return row(gtx, 6, ws...)
			})
	})
}

// layoutChanged lists the files the conversation edited (ChatChangedFiles).
func (v *chatView) layoutChanged(gtx C) D {
	a := v.a
	edited := v.c.chat.EditedFiles()
	if len(edited) == 0 {
		return D{}
	}
	more := len(edited) - maxChangedFiles
	if more > 0 {
		edited = edited[:maxChangedFiles]
	}
	return layout.Inset{Left: 12, Right: 12, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
		return column(gtx, 2,
			func(gtx C) D { return a.muted(gtx, "Changed files") },
			func(gtx C) D { return v.fileLinks(gtx, "changed", edited, v.root()) },
			func(gtx C) D {
				if more <= 0 {
					return D{}
				}
				return a.muted(gtx, fmt.Sprintf("and %d more", more))
			})
	})
}

// layoutComposer is the message box: attachments, the text, the attach
// button, the context fill and Send or Stop (ChatComposer).
func (v *chatView) layoutComposer(gtx C) D {
	a, c := v.a, v.c
	ch := &c.chat
	id := c.info.ID
	// While a picker shows, it takes the list keys first.
	// Enter sends, Shift+Enter is a newline (the editor's own), Escape stops
	// a running turn.
	filters := []event.Filter{key.Filter{Focus: &v.editor, Name: key.NameReturn}, key.Filter{Focus: &v.editor, Name: key.NameEnter},
		key.Filter{Focus: &v.editor, Name: key.NameEscape}}
	if v.popupTakesKeys() {
		for _, f := range v.popupKeyFilters() {
			filters = append(filters, f)
		}
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		if v.onPopupKey(popupKeyOf(e)) {
			continue
		}
		switch e.Name {
		case key.NameEscape:
			if ch.Busy {
				a.Cancel(id)
			}
		case key.NameReturn, key.NameEnter:
			a.Send(id)
		}
	}
	for {
		ev, ok := v.editor.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.ChangeEvent); ok {
			c.reportDraft()
			a.chatChanged()
		}
	}
	if v.focusReq {
		v.focusReq = false
		gtx.Execute(key.FocusCmd{Tag: &v.editor})
	}
	agent := c.info.Agent
	hint := "Message " + agent + " (Enter to send, Shift+Enter newline, / for prompts, @ for files)"
	if a.s.Mac {
		hint = "Message " + agent + " (Enter to send, ⇧Enter newline, / for prompts, @ for files)"
	}
	if ch.Busy {
		hint = agent + " is working… (Esc to stop)"
	}
	root := v.root()
	return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return box(gtx, a.kit.C("--bg-raised"), a.kit.C("--border"), 8, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return column(gtx, 6,
				func(gtx C) D {
					if len(c.attachments) == 0 {
						return D{}
					}
					for len(v.attach) < len(c.attachments) {
						v.attach = append(v.attach, controls.Badge{})
					}
					removed := -1
					var ws []layout.Widget
					for i, at := range c.attachments {
						b := &v.attach[i]
						if b.Removed() {
							removed = i
						}
						ws = append(ws, func(gtx C) D {
							return b.Layout(gtx, a.kit, controls.BadgeProps{Text: attachmentLabel(at, root), Style: controls.BadgeLightBorder, Removable: true})
						})
					}
					d := row(gtx, 4, ws...)
					if removed >= 0 {
						a.Detach(id, removed)
						v.attach = nil
					}
					return d
				},
				func(gtx C) D {
					gtx.Constraints.Max.Y = gtx.Dp(200)
					gtx.Constraints.Min.Y = gtx.Dp(40)
					ed := material.Editor(a.s.Mat, &v.editor, hint)
					ed.Color, ed.HintColor, ed.SelectionColor = a.kit.C("--fg"), a.kit.C("--fg-faint"), a.kit.C("--selection")
					ed.TextSize = unit.Sp(13)
					return ed.Layout(gtx)
				},
				func(gtx C) D {
					return spread(gtx, func(gtx C) D {
						return row(gtx, 8,
							func(gtx C) D {
								d, ok := a.btn(gtx, v.btns.get("attach"), "+ current file", controls.Ghost, false)
								if ok {
									v.attachActiveFile()
								}
								return d
							},
							func(gtx C) D {
								p := ch.Totals.ContextPercent()
								if p < 0 {
									return D{}
								}
								col := "--fg-muted"
								switch {
								case p >= 90:
									col = "--danger"
								case p >= 70:
									col = "--warn"
								}
								return a.text(gtx, fmt.Sprintf("context %d%%", p), col, controls.TextStyle{Size: 12})
							})
					}, func(gtx C) D {
						if ch.Busy {
							d, ok := a.btn(gtx, v.btns.get("stop"), "Stop", controls.Danger, false)
							if ok {
								a.Cancel(id)
							}
							return d
						}
						d, ok := a.btn(gtx, v.btns.get("send"), "Send", controls.Primary, strings.TrimSpace(v.draft()) == "")
						if ok {
							a.Send(id)
						}
						return d
					})
				})
		})
	})
}

// attachActiveFile attaches the file of the tab the user was in before the
// chat (the web UI attaches the active tab's file; a click on the chat's
// button makes the chat active, so the tab before it is taken).
func (v *chatView) attachActiveFile() {
	s := v.a.s
	ids := append(s.BackHistory(), s.ActiveTab())
	for i := len(ids) - 1; i >= 0; i-- {
		if t, ok := s.Tab(ids[i]); ok && t.Kind == "file" && t.Path != "" {
			v.a.Attach(v.c.info.ID, as.Attachment{Path: t.Path})
			return
		}
	}
}
