package shell

import (
	"image"
	"slices"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Toasts are passing notifications in the bottom right corner, above the
// status bar (store/dialog.ts showToast, components/layout/Toasts.tsx):
// they stack, the same message twice shows once (the newer replaces the
// older), a click closes one, and each goes after its time: errors stay
// longer, they need reading (lib/toastChannel.ts).

// ToastKind is a toast's look and default duration.
type ToastKind uint8

const (
	ToastInfo ToastKind = iota
	ToastSuccess
	ToastWarning
	ToastError
)

// ToastDuration is how long a toast of a kind stays by default.
func ToastDuration(k ToastKind) time.Duration {
	switch k {
	case ToastError:
		return 6 * time.Second
	case ToastWarning:
		return 4 * time.Second
	}
	return 2500 * time.Millisecond
}

type toast struct {
	message string
	kind    ToastKind
	until   time.Time
	click   widget.Clickable
}

type toasts struct {
	mu   sync.Mutex
	list []*toast
	now  func() time.Time // tests
}

// maxToasts on screen; older ones go first.
const maxToasts = 5

// Toast shows a passing notification; safe from any goroutine.
func (s *Shell) Toast(message string, kind ToastKind) {
	s.toasts.add(message, kind, ToastDuration(kind))
	s.Invalidate()
}

// Toasts are the messages of the toasts that have not gone yet, oldest
// first (tests, and areas that check what the user was told); safe from any
// goroutine.
func (s *Shell) Toasts() []string {
	t := &s.toasts
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.clock()
	var out []string
	for _, x := range t.list {
		if now.Before(x.until) {
			out = append(out, x.message)
		}
	}
	return out
}

func (t *toasts) clock() time.Time {
	if t.now != nil {
		return t.now()
	}
	return time.Now()
}

func (t *toasts) add(message string, kind ToastKind, d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.list = slices.DeleteFunc(t.list, func(x *toast) bool { return x.message == message })
	t.list = append(t.list, &toast{message: message, kind: kind, until: t.clock().Add(d)})
	if len(t.list) > maxToasts {
		t.list = t.list[len(t.list)-maxToasts:]
	}
}

// live drops the expired toasts and returns the rest, oldest first, and
// when the next one expires.
func (t *toasts) live() ([]*toast, time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.clock()
	t.list = slices.DeleteFunc(t.list, func(x *toast) bool { return !x.until.After(now) })
	var next time.Time
	for _, x := range t.list {
		if next.IsZero() || x.until.Before(next) {
			next = x.until
		}
	}
	return slices.Clone(t.list), next
}

func (t *toasts) remove(x *toast) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.list = slices.DeleteFunc(t.list, func(y *toast) bool { return y == x })
}

func (t *toasts) layout(gtx C, s *Shell) {
	list, next := t.live()
	if len(list) == 0 {
		return
	}
	gtx.Execute(op.InvalidateCmd{At: next})
	max := gtx.Constraints.Max
	y := max.Y - gtx.Dp(24) - gtx.Dp(12) // above the status bar
	for i := len(list) - 1; i >= 0; i-- {
		x := list[i]
		if x.click.Clicked(gtx) {
			t.remove(x)
			continue
		}
		m := Record(gtx, func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			gtx.Constraints.Max.X = min(max.X-gtx.Dp(24), gtx.Dp(380))
			return x.click.Layout(gtx, func(gtx C) D {
				return Card(gtx, s.Color("--bg-raised"), s.Color(toastBorder(x.kind)), func(gtx C) D {
					return layout.UniformInset(dp(10)).Layout(gtx, func(gtx C) D {
						l := material.Body2(s.Mat, x.message)
						l.Color = s.Color("--fg")
						return l.Layout(gtx)
					})
				})
			})
		})
		y -= m.Dims.Size.Y
		o := op.Offset(image.Pt(max.X-gtx.Dp(12)-m.Dims.Size.X, y)).Push(gtx.Ops)
		m.Call.Add(gtx.Ops)
		o.Pop()
		y -= gtx.Dp(8)
	}
}

func toastBorder(k ToastKind) string {
	switch k {
	case ToastError:
		return "--danger"
	case ToastWarning:
		return "--warn"
	case ToastSuccess:
		return "--ok"
	}
	return "--border"
}
