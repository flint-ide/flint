//go:build !linux

package main

import "time"

// swapTotal: the LD_PRELOAD eglSwapBuffers timer is Linux only; -1 means
// "not measured".
func swapTotal() time.Duration { return -1 }
