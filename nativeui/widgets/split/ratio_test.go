package split

import (
	"math"
	"testing"
)

func TestFirstSize(t *testing.T) {
	// total 1005, handle 5: 1000 px to share
	for _, c := range []struct {
		name                         string
		ratio                        float32
		total, handle, minF, minS, w int
	}{
		{"half", 0.5, 1005, 5, 0, 0, 500},
		{"quarter", 0.25, 1005, 5, 0, 0, 250},
		{"clamped by minFirst", 0.01, 1005, 5, 100, 0, 100},
		{"clamped by minSecond", 0.99, 1005, 5, 0, 100, 900},
		{"ratio over 1", 7, 1005, 5, 0, 0, 1000},
		{"negative ratio", -1, 1005, 5, 0, 0, 0},
		{"NaN is half", float32(math.NaN()), 1005, 5, 0, 0, 500},
		{"minimums don't fit: proportional", 0.5, 105, 5, 300, 100, 75},
		{"no space", 0.5, 3, 5, 0, 0, 0},
		{"zero total", 0.5, 0, 0, 10, 10, 0},
		{"negative minimums ignored", 0.5, 105, 5, -5, -5, 50},
	} {
		if got := FirstSize(c.ratio, c.total, c.handle, c.minF, c.minS); got != c.w {
			t.Errorf("%s: FirstSize = %d, want %d", c.name, got, c.w)
		}
	}
}

func TestRatio(t *testing.T) {
	if got := Ratio(250, 1005, 5, 0, 0); got != 0.25 {
		t.Errorf("Ratio = %v", got)
	}
	if got := Ratio(10, 1005, 5, 100, 0); got != 0.1 { // clamped up to 100 of 1000
		t.Errorf("clamped = %v", got)
	}
	if got := Ratio(999, 1005, 5, 0, 100); got != 0.9 {
		t.Errorf("clamped second = %v", got)
	}
	if got := Ratio(5, 5, 5, 0, 0); got != 0.5 {
		t.Errorf("no space = %v", got)
	}
	if got := Ratio(0, 105, 5, 300, 100); got != 0.75 {
		t.Errorf("minimums don't fit = %v", got)
	}
}

func TestRoundTrip(t *testing.T) {
	for px := 0; px <= 997; px += 37 {
		r := Ratio(px, 1003, 6, 0, 0)
		if got := FirstSize(r, 1003, 6, 0, 0); got != px {
			t.Errorf("px %d -> ratio %v -> %d", px, r, got)
		}
	}
}

func TestDragged(t *testing.T) {
	r := Dragged(0.5, 100, 1005, 5, 0, 0) // 500 -> 600
	if got := FirstSize(r, 1005, 5, 0, 0); got != 600 {
		t.Errorf("dragged right: %d", got)
	}
	r = Dragged(0.5, -10000, 1005, 5, 50, 0) // far left: stops at the minimum
	if got := FirstSize(r, 1005, 5, 50, 0); got != 50 {
		t.Errorf("dragged past min: %d", got)
	}
	r = Dragged(0.5, 10000, 1005, 5, 0, 70)
	if got := FirstSize(r, 1005, 5, 0, 70); got != 930 {
		t.Errorf("dragged past max: %d", got)
	}
	// A ratio outside the allowed range is first clamped, then moved.
	r = Dragged(0.01, 20, 1005, 5, 100, 0)
	if got := FirstSize(r, 1005, 5, 100, 0); got != 120 {
		t.Errorf("from clamped: %d", got)
	}
}
