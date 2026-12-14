//go:build darwin && cgo

package platform

// The Go functions the Objective-C code calls back. They live in a file of
// their own: cgo copies the preamble of a file with //export into every C
// file it generates, so the preambles that define Objective-C classes and
// functions (notify_darwin.go, pickers_darwin.go, macos_darwin.go) must not
// have exports.

/*
#include <stdint.h>
*/
import "C"

import "runtime/cgo"

//export flintNoteResult
func flintNoteResult(h C.uintptr_t, ok C.int, err *C.char) {
	r := noteResult{ok: ok != 0}
	if err != nil {
		r.err = errorString(C.GoString(err))
	}
	cgo.Handle(h).Value().(chan noteResult) <- r
}

//export flintNoteClicked
func flintNoteClicked(ident, action, userInfo *C.char) {
	noteClicked(C.GoString(ident), C.GoString(action), C.GoString(userInfo))
}

//export flintPickResult
func flintPickResult(h C.uintptr_t, path *C.char) {
	var r pickResult
	if path != nil {
		p := C.GoString(path)
		r = &p
	}
	cgo.Handle(h).Value().(chan pickResult) <- r
}

//export flintActiveChanged
func flintActiveChanged(active C.int) { activeChanged(active != 0) }

type errorString string

func (e errorString) Error() string { return string(e) }
