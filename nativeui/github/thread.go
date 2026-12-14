package github

import (
	"strings"

	"gioui.org/layout"

	gh "flint/internal/github"
	"flint/nativeui/markdown"
	"flint/nativeui/widgets/controls"
)

// Review threads, the new-comment box and the review bar
// (components/github/ReviewThread.tsx, ReviewBar.tsx). Markdown is drawn by
// nativeui/markdown from the comment's source (the web UI shows Go's HTML
// of it); links open in the browser.

// mdBody is a Markdown text drawn compact, sized to its content.
type mdBody struct{ v *markdown.View }

func (a *Area) newBody() *mdBody {
	b := &mdBody{}
	b.v = markdown.New(markdown.Options{Compact: true, Embedded: true, Invalidate: a.s.Invalidate,
		OnLink: func(l markdown.Link) {
			if l.Kind == markdown.LinkExternal {
				a.OpenInBrowser(l.Href)
			}
		}})
	return b
}

func (b *mdBody) layout(gtx C, a *Area, src string) D {
	b.v.SetSource(src)
	return b.v.Layout(gtx, a.s.Theme, a.s.UIShaper)
}

// bodies keeps a Markdown view per id (comment, review) between frames.
type bodies map[string]*mdBody

func (m bodies) get(a *Area, id string) *mdBody {
	b := m[id]
	if b == nil {
		b = a.newBody()
		m[id] = b
	}
	return b
}

// threadView is the state of a thread kept between frames: unsent text and
// whether it is open survive a reload (ReviewThread.tsx useSticky).
type threadView struct {
	open       bool
	openFor    *bool // the resolved state open was set for
	head       clickRow
	reply      controls.TextArea
	send       button
	toggle     button
	openOnGH   map[string]*iconButton
	bodies     bodies
	lastBodyID string
}

func (a *Area) threadState(id string) *threadView {
	if a.threads == nil {
		a.threads = map[string]*threadView{}
	}
	t := a.threads[id]
	if t == nil {
		t = &threadView{openOnGH: map[string]*iconButton{}, bodies: bodies{}}
		a.threads[id] = t
	}
	return t
}

// layoutThread draws a review thread: a head that collapses it, its
// comments, a reply box and Resolve. Resolved threads start collapsed.
// label goes in the head (e.g. "Outdated · head line 12").
func (a *Area) layoutThread(gtx C, root string, number int, th gh.Thread, label string) D {
	v := a.threadState(th.ID)
	if v.openFor == nil || *v.openFor != th.Resolved {
		r := th.Resolved
		v.openFor, v.open = &r, !r
	}
	busy := a.Busy(root, number) != ""
	border := a.s.Color("--border")
	bg := a.s.Color("--bg-raised")
	if th.Resolved {
		bg = a.s.Color("--bg-editor")
	}
	return boxed(gtx, border, bg, 6, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		parts := []layout.Widget{func(gtx C) D {
			d, clicked, _ := v.head.layout(gtx, a, false, func(gtx C) D { return a.threadHead(gtx, th, label, v.open) })
			if clicked {
				v.open = !v.open
			}
			return d
		}}
		if v.open {
			for _, c := range th.Comments {
				parts = append(parts, func(gtx C) D { return a.layoutComment(gtx, v, c) })
			}
			parts = append(parts, func(gtx C) D { return a.threadActions(gtx, root, number, th, v, busy) })
		}
		return vcol(gtx, 6, parts...)
	})
}

func (a *Area) threadHead(gtx C, th gh.Thread, label string, open bool) D {
	kids := []layout.FlexChild{rigid(func(gtx C) D { return a.twisty(gtx, open) })}
	if label != "" {
		kids = append(kids, rigid(func(gtx C) D { return a.muted(gtx, label) }))
	}
	if !open && len(th.Comments) > 0 {
		first := th.Comments[0]
		kids = append(kids, layout.Flexed(1, func(gtx C) D {
			return hrow(gtx, 4,
				rigid(func(gtx C) D { return a.text(gtx, first.Author, txt{bold: true, size: 12}) }),
				layout.Flexed(1, func(gtx C) D { return a.muted(gtx, FirstLine(first.Body)) }))
		}))
	} else {
		kids = append(kids, grow())
	}
	if th.Resolved {
		l := "Resolved"
		if th.ResolvedBy != "" {
			l += " by " + th.ResolvedBy
		}
		kids = append(kids, rigid(func(gtx C) D { return a.badge(gtx, Badge{l, ToneOK}) }))
	}
	if len(th.Comments) > 1 {
		kids = append(kids, rigid(func(gtx C) D { return a.muted(gtx, Plural(len(th.Comments), "comment")) }))
	}
	return hrow(gtx, 6, kids...)
}

func (a *Area) layoutComment(gtx C, v *threadView, c gh.Comment) D {
	author := c.Author
	if author == "" {
		author = "ghost"
	}
	ob := v.openOnGH[c.ID]
	if ob == nil {
		ob = &iconButton{}
		v.openOnGH[c.ID] = ob
	}
	return vcol(gtx, 2,
		func(gtx C) D {
			kids := []layout.FlexChild{
				rigid(func(gtx C) D { return a.text(gtx, author, txt{bold: true, size: 12}) }),
				rigid(func(gtx C) D { return a.muted(gtx, TimeAgo(c.CreatedAt, a.Now())) }),
			}
			if c.Pending {
				kids = append(kids, rigid(func(gtx C) D { return a.badge(gtx, Badge{"Pending", TonePending}) }))
			}
			kids = append(kids, grow())
			if strings.HasPrefix(c.URL, "http") {
				kids = append(kids, rigid(func(gtx C) D {
					d, ok := ob.layout(gtx, a, "external", "Open on GitHub", false)
					if ok {
						a.OpenInBrowser(c.URL)
					}
					return d
				}))
			}
			return hrow(gtx, 6, kids...)
		},
		func(gtx C) D { return v.bodies.get(a, c.ID).layout(gtx, a, c.Body) })
}

// threadActions are the reply box, Reply and Resolve / Unresolve.
func (a *Area) threadActions(gtx C, root string, number int, th gh.Thread, v *threadView, busy bool) D {
	send := func() {
		body := v.reply.Text()
		if strings.TrimSpace(body) == "" || busy {
			return
		}
		a.Reply(root, number, th.ID, body, func(ok bool) {
			if ok {
				v.reply.SetText("")
			}
		})
	}
	canToggle := th.CanResolve
	if th.Resolved {
		canToggle = th.CanUnresolve
	}
	parts := []layout.Widget{}
	if th.CanReply {
		parts = append(parts, func(gtx C) D {
			d := v.reply.Layout(gtx, a.kit, controls.TextAreaProps{Size: controls.SM, SubmitOnMod: true,
				Placeholder: "Reply… (" + a.s.FormatKeys("Mod+Enter") + " to send)"})
			if _, ok := v.reply.Submitted(); ok {
				send()
			}
			return d
		})
	}
	parts = append(parts, func(gtx C) D {
		kids := []layout.FlexChild{}
		if th.CanReply {
			kids = append(kids, rigid(func(gtx C) D {
				d, ok := v.send.layout(gtx, a, "Reply", controls.Primary, strings.TrimSpace(v.reply.Text()) == "" || busy)
				if ok {
					send()
				}
				return d
			}))
		}
		kids = append(kids, grow())
		if canToggle {
			label := "Resolve"
			if th.Resolved {
				label = "Unresolve"
			}
			kids = append(kids, rigid(func(gtx C) D {
				d, ok := v.toggle.layout(gtx, a, label, controls.Plain, busy)
				if ok {
					a.SetResolved(root, number, th.ID, !th.Resolved)
				}
				return d
			}))
		}
		return hrow(gtx, 6, kids...)
	})
	return vcol(gtx, 6, parts...)
}

// composer is the new-comment box: a single comment now, or part of my
// review (ReviewThread.tsx CommentComposer).
type composer struct {
	body              controls.TextArea
	review, single, x button
}

// layoutComposer draws the box for a 1-based line on side; done runs once
// the comment was added or the box cancelled.
func (a *Area) layoutComposer(gtx C, c *composer, root string, number int, path, side string, line int, pendingReview bool, done func()) D {
	busy := a.Busy(root, number) != ""
	post := func(review bool) {
		body := c.body.Text()
		if strings.TrimSpace(body) == "" || busy {
			return
		}
		a.AddComment(root, number, gh.NewComment{Path: path, Line: line, Side: side, Body: body, Review: review}, func(ok bool) {
			if ok {
				c.body.SetText("")
				done()
			}
		})
	}
	cancel := func() {
		c.body.SetText("")
		done()
	}
	empty := strings.TrimSpace(c.body.Text()) == ""
	return boxed(gtx, a.s.Color("--border"), a.s.Color("--bg-raised"), 6, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return vcol(gtx, 6,
			func(gtx C) D {
				return a.muted(gtx, "New comment on "+SideName(side)+" line "+itoa(line))
			},
			func(gtx C) D {
				d := c.body.Layout(gtx, a.kit, controls.TextAreaProps{Size: controls.SM, SubmitOnMod: true,
					Placeholder: "Leave a comment (Markdown). " + a.s.FormatKeys("Mod+Enter") + " adds it to your review."})
				if _, ok := c.body.Submitted(); ok {
					post(true)
				}
				if c.body.Cancelled() && c.body.Text() == "" {
					cancel()
				}
				return d
			},
			func(gtx C) D {
				label := "Start a review"
				if pendingReview {
					label = "Add review comment"
				}
				return hrow(gtx, 6,
					rigid(func(gtx C) D {
						d, ok := c.review.layout(gtx, a, label, controls.Primary, empty || busy)
						if c.review.Hovered() {
							a.s.Tooltip("Only you see it until the review is submitted (" + a.s.FormatKeys("Mod+Enter") + ")")
						}
						if ok {
							post(true)
						}
						return d
					}),
					rigid(func(gtx C) D {
						d, ok := c.single.layout(gtx, a, "Add single comment", controls.Plain, empty || busy)
						if c.single.Hovered() {
							a.s.Tooltip("Posted right away")
						}
						if ok {
							post(false)
						}
						return d
					}),
					grow(),
					rigid(func(gtx C) D {
						d, ok := c.x.layout(gtx, a, "Cancel", controls.Ghost, false)
						if ok {
							cancel()
						}
						return d
					}))
			})
	})
}

// reviewBar is "Submit review": a summary plus Comment / Approve / Request
// changes, and my pending review (ReviewBar.tsx).
type reviewBar struct {
	body                              controls.TextArea
	expanded                          bool
	discard, comment, approve, reject button
}

func (a *Area) layoutReviewBar(gtx C, rb *reviewBar, root string, d *gh.Details) D {
	if d.State != "OPEN" {
		return D{}
	}
	busy := a.Busy(root, d.Number)
	pending := -1
	if d.PendingReviewID != "" {
		pending = d.PendingReviewComments
	}
	submit := func(event string) {
		a.SubmitReview(root, d.Number, event, rb.body.Text(), func(ok bool) {
			if ok {
				rb.body.SetText("")
				rb.expanded = false
			}
		})
	}
	// GitHub needs a summary for "comment" and "request changes" unless the
	// review has comments.
	needsBody := strings.TrimSpace(rb.body.Text()) == "" && pending <= 0
	fill(gtx, a.s.Color("--border"), rectWH(gtx.Constraints.Max.X, max(gtx.Dp(1), 1)))
	return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		parts := []layout.Widget{}
		if pending >= 0 {
			parts = append(parts, func(gtx C) D {
				return hrow(gtx, 6,
					rigid(func(gtx C) D { return a.badge(gtx, Badge{"Pending review", TonePending}) }),
					layout.Flexed(1, func(gtx C) D {
						return a.muted(gtx, Plural(pending, "comment")+" only you can see until you submit")
					}),
					rigid(func(gtx C) D {
						dd, ok := rb.discard.layout(gtx, a, "Discard", controls.Ghost, busy != "")
						if ok {
							a.DiscardReview(root, d.Number, pending)
						}
						return dd
					}))
			})
		}
		parts = append(parts, func(gtx C) D {
			size := controls.SM
			if rb.expanded {
				size = controls.MD
			}
			dd := rb.body.Layout(gtx, a.kit, controls.TextAreaProps{Size: size, Placeholder: "Review summary (Markdown, optional for approvals)"})
			if rb.body.Focused(gtx) {
				rb.expanded = true
			}
			return dd
		}, func(gtx C) D {
			kids := []layout.FlexChild{}
			if busy == "submit" {
				kids = append(kids, rigid(func(gtx C) D { return a.muted(gtx, "Submitting…") }))
			}
			kids = append(kids, grow(),
				rigid(func(gtx C) D {
					dd, ok := rb.comment.layout(gtx, a, "Comment", controls.Plain, busy != "" || needsBody)
					if rb.comment.Hovered() {
						a.s.Tooltip("Submit general feedback")
					}
					if ok {
						submit("COMMENT")
					}
					return dd
				}),
				rigid(func(gtx C) D {
					dd, ok := rb.approve.layout(gtx, a, "Approve", controls.Plain, busy != "")
					if ok {
						submit("APPROVE")
					}
					return dd
				}),
				rigid(func(gtx C) D {
					dd, ok := rb.reject.layout(gtx, a, "Request changes", controls.Plain, busy != "" || needsBody)
					if ok {
						submit("REQUEST_CHANGES")
					}
					return dd
				}))
			return hrow(gtx, 6, kids...)
		})
		return vcol(gtx, 6, parts...)
	})
}
