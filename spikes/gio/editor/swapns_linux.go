//go:build linux

package main

// Reads the eglSwapBuffers timer of bench/swapshim.so when it is preloaded.

/*
#cgo LDFLAGS: -ldl
#define _GNU_SOURCE
#include <dlfcn.h>
#include <stdint.h>
static volatile int64_t *swapTotal(void) {
	return (volatile int64_t *)dlsym(RTLD_DEFAULT, "spike_swap_ns_total");
}
static int64_t readI64(volatile int64_t *p) { return p ? *p : -1; }
*/
import "C"

import "time"

var swapTotalPtr = C.swapTotal()

// swapTotal returns the total time spent in eglSwapBuffers, or -1 without
// the shim.
func swapTotal() time.Duration { return time.Duration(C.readI64(swapTotalPtr)) }
