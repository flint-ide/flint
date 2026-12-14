//go:build darwin && cgo

package platform

/*
#cgo CFLAGS: -x objective-c -fobjc-arc -Wno-deprecated-declarations
#cgo LDFLAGS: -framework AppKit -framework UniformTypeIdentifiers

#include <stdlib.h>
#import <AppKit/AppKit.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>

// Ported from Wails v3.1.0 pkg/application/dialogs_darwin.go
// (showOpenFileDialog, showSaveFileDialog): the panel on the main thread,
// a sheet on the window when there is one, the path back through a
// callback (flintPickResult, darwin_export.go). Filters: UTTypes for the
// extensions on macOS 11 and later, as Wails; allowedFileTypes when an
// extension has none (or before 11).

extern void flintPickResult(uintptr_t h, char *path);

static int flintIsMainThread(void) { return [NSThread isMainThread]; }

static void flintSetAllowed(NSSavePanel *panel, NSArray<NSString *> *exts) {
	if (@available(macOS 11.0, *)) {
		NSMutableArray<UTType *> *types = [NSMutableArray array];
		for (NSString *ext in exts) {
			UTType *t = [UTType typeWithFilenameExtension:ext];
			if (t == nil) {
				types = nil;
				break;
			}
			[types addObject:t];
		}
		if (types != nil) {
			panel.allowedContentTypes = types;
			return;
		}
	}
	panel.allowedFileTypes = exts;
}

static void flintRunPanel(uintptr_t h, NSSavePanel *panel, uintptr_t view) {
	void (^done)(NSModalResponse) = ^(NSModalResponse r) {
		if (r == NSModalResponseOK && panel.URL != nil) {
			flintPickResult(h, (char *)panel.URL.path.UTF8String);
		} else {
			flintPickResult(h, NULL);
		}
	};
	NSWindow *win = view != 0 ? ((__bridge NSView *)(void *)view).window : nil;
	if (win != nil) {
		[panel beginSheetModalForWindow:win completionHandler:done];
	} else {
		[panel beginWithCompletionHandler:done];
	}
}

// The strings are copied before the call returns (Go frees them).
static void flintPickOpen(uintptr_t h, uintptr_t view, const char *message, const char *exts) {
	NSString *msg = message != NULL ? [NSString stringWithUTF8String:message] : nil;
	NSArray<NSString *> *list = exts != NULL ? [[NSString stringWithUTF8String:exts] componentsSeparatedByString:@";"] : nil;
	dispatch_async(dispatch_get_main_queue(), ^{
		NSOpenPanel *panel = [NSOpenPanel openPanel];
		panel.canChooseFiles = YES;
		panel.canChooseDirectories = NO;
		panel.allowsMultipleSelection = NO;
		panel.resolvesAliases = YES;
		if (msg != nil) {
			panel.message = msg;
		}
		if (list.count > 0) {
			flintSetAllowed(panel, list);
		}
		flintRunPanel(h, panel, view);
	});
}

static void flintPickSave(uintptr_t h, uintptr_t view, const char *message, const char *dir, const char *name) {
	NSString *msg = message != NULL ? [NSString stringWithUTF8String:message] : nil;
	NSString *d = dir != NULL ? [NSString stringWithUTF8String:dir] : nil;
	NSString *n = name != NULL ? [NSString stringWithUTF8String:name] : nil;
	dispatch_async(dispatch_get_main_queue(), ^{
		NSSavePanel *panel = [NSSavePanel savePanel];
		panel.canCreateDirectories = YES;
		if (msg != nil) {
			panel.message = msg;
		}
		if (d != nil) {
			panel.directoryURL = [NSURL fileURLWithPath:d isDirectory:YES];
		}
		if (n != nil) {
			panel.nameFieldStringValue = n;
		}
		flintRunPanel(h, panel, view);
	});
}
*/
import "C"

import (
	"errors"
	"runtime/cgo"
	"strings"
	"unsafe"
)

// pickResult is a panel's answer: the path, or nil when cancelled.
type pickResult = *string

var errMainThread = errors.New("file dialog: called on the main thread, which runs the panel (call it from a goroutine)")

// cstr is s as a C string, nil for "" (freed by the caller).
func cstr(s string) *C.char {
	if s == "" {
		return nil
	}
	return C.CString(s)
}

func runPicker(start func(h C.uintptr_t)) (string, error) {
	if C.flintIsMainThread() != 0 {
		return "", errMainThread
	}
	ch := make(chan pickResult, 1)
	h := cgo.NewHandle(ch)
	defer h.Delete()
	start(C.uintptr_t(h))
	if p := <-ch; p != nil {
		return *p, nil
	}
	return "", nil
}

func pickFile(parent uintptr, title string, filters []FileFilter) (string, error) {
	msg := cstr(title)
	exts := cstr(strings.Join(filterExtensions(filters), ";"))
	defer C.free(unsafe.Pointer(msg))
	defer C.free(unsafe.Pointer(exts))
	return runPicker(func(h C.uintptr_t) { C.flintPickOpen(h, C.uintptr_t(parent), msg, exts) })
}

func pickSaveFile(parent uintptr, title, dir, name string) (string, error) {
	msg, cdir, cname := cstr(title), cstr(dir), cstr(name)
	defer C.free(unsafe.Pointer(msg))
	defer C.free(unsafe.Pointer(cdir))
	defer C.free(unsafe.Pointer(cname))
	return runPicker(func(h C.uintptr_t) { C.flintPickSave(h, C.uintptr_t(parent), msg, cdir, cname) })
}
