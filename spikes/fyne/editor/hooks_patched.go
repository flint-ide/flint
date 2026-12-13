//go:build fynehook

package main

import "fyne.io/fyne/v2/framehook"

func installHooks(h *frameHooks) bool {
	framehook.BeforeTick = h.beforeTick
	framehook.BeforePaint = h.beforePaint
	framehook.BeforeSwap = h.beforeSwap
	framehook.AfterSwap = h.afterSwap
	return true
}
