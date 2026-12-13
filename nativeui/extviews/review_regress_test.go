package extviews

import (
	"math"
	"sync/atomic"
	"testing"
	"time"
)

// Found in review: a y range near the float64 limits made niceTicks return no
// ticks and chartGeometry index an empty slice (a panic in Layout).
func TestChartHugeValuesDontPanic(t *testing.T) {
	for name, c := range map[string]Chart{
		"line range overflows": {Type: "line", X: ChartXAxis{Type: "number"}, Series: []Series{{ID: "a", Points: []Point{pt(1.0, -1e308), pt(2.0, 1e308)}}}},
		"bar near max":         {Type: "bar", X: ChartXAxis{Type: "category"}, Series: []Series{{ID: "a", Points: []Point{pt("x", 1.7e308)}}}},
		"x range overflows":    {Type: "line", X: ChartXAxis{Type: "number"}, Series: []Series{{ID: "a", Points: []Point{pt(-1e308, 1.0), pt(1e308, 2.0)}}}},
	} {
		t.Run(name, func(t *testing.T) {
			g := chartGeometry(c, 400, 200, time.UTC)
			for _, tk := range append(g.YTicks, g.XTicks...) {
				if math.IsNaN(tk.At) {
					t.Fatalf("NaN tick position: %+v", g)
				}
			}
		})
	}
}

// Found in review: reopening a node while its first load is still running
// let the older answer replace the newer children.
func TestTreeKeepsNewestChildren(t *testing.T) {
	var calls atomic.Int32
	slow := make(chan struct{})
	done := make(chan struct{}, 2)
	cb := callbacks{
		resolve: func(parent string) (View, error) {
			if calls.Add(1) == 1 {
				<-slow
				return View{Kind: "tree", Items: []Item{{ID: "old", Label: "old"}}}, nil
			}
			return View{Kind: "tree", Items: []Item{{ID: "new", Label: "new"}}}, nil
		},
		invalidate: func() { done <- struct{}{} },
	}
	tv := newTree(View{Kind: "tree", Items: []Item{{ID: "n", Label: "n", HasChildren: true}}}, cb, nil)
	tv.toggle("n") // open: the first load is slow
	waitFor(t, "the first load", func() bool { return calls.Load() == 1 })
	tv.toggle("n") // close
	tv.toggle("n") // open: the second load answers at once
	<-done
	close(slow)
	time.Sleep(20 * time.Millisecond) // the stale answer arrives and must be dropped
	if rows := tv.visibleRows(); len(rows) < 2 || rows[1].item.ID != "new" {
		t.Fatalf("rows = %+v", rows)
	}
}

// slowVisibleHost answers view/visible slowly, so that separate goroutines
// would deliver the calls out of order.
type slowVisibleHost struct{ *fakeHost }

func (h slowVisibleHost) SetViewVisible(view, key string, visible bool) error {
	if visible {
		time.Sleep(30 * time.Millisecond)
	}
	return h.fakeHost.SetViewVisible(view, key, visible)
}

// Found in review: view/visible calls went out from separate goroutines and
// could end on "visible" for a panel that was hidden.
func TestVisibleEndsOnLatestState(t *testing.T) {
	h := slowVisibleHost{&fakeHost{views: map[string]View{"": mustDecode(t, docTree)}}}
	p := newTestPanel(h, "tree")
	waitView(t, p)
	p.SetActive(false)
	p.SetActive(true)
	p.SetActive(false)
	waitFor(t, "view/visible settles", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return !p.visSending
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	if n := len(h.visible); n == 0 || h.visible[n-1] {
		t.Fatalf("visible = %v, want it to end on false", h.visible)
	}
	for i := 1; i < len(h.visible); i++ {
		if h.visible[i] == h.visible[i-1] {
			t.Fatalf("visible = %v: repeated state", h.visible)
		}
	}
	p.Close()
}
