// Package split is a draggable split pane: two panes and a handle between
// them. The sizing math (ratio, minimum sizes) is in plain functions with no
// Gio dependency; Split (split.go) lays out and handles the drag.
package split

import "math"

// FirstSize returns the size in pixels of the first pane, for a container
// total pixels long along the split axis, a handle handle pixels thick and the
// first pane's share ratio (0..1) of the space the handle leaves. The result
// keeps the first pane at least minFirst and the second at least minSecond
// pixels. When both minimums don't fit, the space is shared in their
// proportion. The result is always in [0, total-handle].
func FirstSize(ratio float32, total, handle, minFirst, minSecond int) int {
	avail := max(total-handle, 0)
	minFirst, minSecond = max(minFirst, 0), max(minSecond, 0)
	if minFirst+minSecond > avail {
		if minFirst+minSecond == 0 {
			return 0
		}
		return int(math.Round(float64(avail) * float64(minFirst) / float64(minFirst+minSecond)))
	}
	if ratio != ratio { // NaN
		ratio = 0.5
	}
	px := int(math.Round(float64(ratio) * float64(avail)))
	return min(max(px, minFirst), avail-minSecond)
}

// Ratio is the inverse of FirstSize: the ratio that gives a first pane of
// firstPx pixels (clamped by the minimums), in 0..1. It is 0.5 when there is
// no space to share.
func Ratio(firstPx, total, handle, minFirst, minSecond int) float32 {
	avail := max(total-handle, 0)
	if avail == 0 {
		return 0.5
	}
	minFirst, minSecond = max(minFirst, 0), max(minSecond, 0)
	if minFirst+minSecond > avail {
		return float32(minFirst) / float32(minFirst+minSecond)
	}
	firstPx = min(max(firstPx, minFirst), avail-minSecond)
	return float32(firstPx) / float32(avail)
}

// Dragged returns the ratio after the handle moved by delta pixels (positive:
// towards the second pane) from where ratio puts it.
func Dragged(ratio float32, delta, total, handle, minFirst, minSecond int) float32 {
	cur := FirstSize(ratio, total, handle, minFirst, minSecond)
	return Ratio(cur+delta, total, handle, minFirst, minSecond)
}
