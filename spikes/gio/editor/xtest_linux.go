//go:build linux

package main

// Real X input for the benchmarks: XTest fake key and button events sent on a
// second X connection, so they go through the X server and Gio's X11 event
// loop exactly as a keyboard's would. t0 is taken just before XFlush.

/*
#cgo LDFLAGS: -lX11 -lXtst
#include <stdlib.h>
#include <X11/Xlib.h>
#include <X11/extensions/XTest.h>
*/
import "C"

import (
	"errors"
	"time"
	"unsafe"
)

type xInput struct{ d *C.Display }

func openXInput() (*xInput, error) {
	d := C.XOpenDisplay(nil)
	if d == nil {
		return nil, errors.New("XOpenDisplay failed")
	}
	return &xInput{d: d}, nil
}

func (x *xInput) keycode(keysym string) C.uint {
	cs := C.CString(keysym)
	defer C.free(unsafe.Pointer(cs))
	return C.uint(C.XKeysymToKeycode(x.d, C.XStringToKeysym(cs)))
}

// Key presses and releases a key (keysym name, e.g. "a", "Return"); it returns
// the time just before the events were flushed to the server.
func (x *xInput) Key(keysym string) time.Time {
	kc := x.keycode(keysym)
	if kc == 0 {
		return time.Now()
	}
	C.XTestFakeKeyEvent(x.d, kc, C.True, 0)
	C.XTestFakeKeyEvent(x.d, kc, C.False, 0)
	t := time.Now()
	C.XFlush(x.d)
	return t
}

// KeyDown / KeyUp for modifiers.
func (x *xInput) KeyDown(keysym string) {
	C.XTestFakeKeyEvent(x.d, x.keycode(keysym), C.True, 0)
	C.XFlush(x.d)
}

func (x *xInput) KeyUp(keysym string) {
	C.XTestFakeKeyEvent(x.d, x.keycode(keysym), C.False, 0)
	C.XFlush(x.d)
}

func (x *xInput) Button(b int) time.Time {
	C.XTestFakeButtonEvent(x.d, C.uint(b), C.True, 0)
	C.XTestFakeButtonEvent(x.d, C.uint(b), C.False, 0)
	t := time.Now()
	C.XFlush(x.d)
	return t
}

func (x *xInput) Move(px, py int) {
	C.XTestFakeMotionEvent(x.d, -1, C.int(px), C.int(py), 0)
	C.XFlush(x.d)
}

func (x *xInput) Close() { C.XCloseDisplay(x.d) }
