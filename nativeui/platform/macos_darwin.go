//go:build darwin && cgo

package platform

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit

#import <AppKit/AppKit.h>

extern void flintActiveChanged(int active);

// Run f on the main thread (synchronously; directly when already there).
static void flintOnMain(void (^f)(void)) {
	if ([NSThread isMainThread]) {
		f();
	} else {
		dispatch_sync(dispatch_get_main_queue(), f);
	}
}

// From Flint's window_darwin.go (the Wails window's), unchanged but for
// running directly on the main thread.
static int flintSetAppearance(int mode) {
	__block int dark = 1;
	flintOnMain(^{
		NSAppearance *a = nil;
		if (mode == 1) a = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
		if (mode == 2) a = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
		NSApp.appearance = a;
		NSAppearanceName best = [NSApp.effectiveAppearance bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]];
		dark = [best isEqualToString:NSAppearanceNameDarkAqua];
	});
	return dark;
}

static int flintSystemPrefersDark(void) {
	NSString *style = [[NSUserDefaults standardUserDefaults] stringForKey:@"AppleInterfaceStyle"];
	return style != nil && [style caseInsensitiveCompare:@"Dark"] == NSOrderedSame;
}

// flintTitlebarMetrics is window_darwin.go's, for the window of view (an
// app.AppKitViewEvent's View) instead of NSApp's main window.
static void flintTitlebarMetrics(uintptr_t view, double *height, double *x, double *y, double *w, double *h) {
	__block double hh = 0, bx = 0, by = 0, bw = 0, bh = 0;
	flintOnMain(^{
		NSWindow *win = view != 0 ? ((__bridge NSView *)(void *)view).window : nil;
		if (!win) return;
		hh = win.frame.size.height - win.contentLayoutRect.size.height;
		NSButton *close = [win standardWindowButton:NSWindowCloseButton];
		if (close) {
			NSRect f = [close convertRect:close.bounds toView:nil];
			bx = f.origin.x;
			bw = f.size.width;
			bh = f.size.height;
			by = win.frame.size.height - f.origin.y - f.size.height;
		}
	});
	*height = hh; *x = bx; *y = by; *w = bw; *h = bh;
}

// flintUnifiedTitlebar puts the content of view's window under a
// transparent title bar with the window buttons still shown: what Gio's
// own Configure does for an undecorated window (gioui.org v0.10.3
// app/os_macos.go: NSWindowStyleMaskFullSizeContentView, a transparent
// title bar, the title hidden, then the layer's frame reset because "when
// toggling the titlebar, the layer doesn't update its frame until the next
// resize"), but without hiding the close, minimize and zoom buttons. No
// NSToolbar: on recent macOS a toolbar draws its own background and the
// title over the content. Returns 0 when view has no window.
static int flintUnifiedTitlebar(uintptr_t view) {
	__block int ok = 0;
	flintOnMain(^{
		NSView *v = (__bridge NSView *)(void *)view;
		NSWindow *win = view != 0 ? v.window : nil;
		if (!win) return;
		if (win.toolbar != nil) {
			win.toolbar = nil;
		}
		win.titlebarAppearsTransparent = YES;
		win.titleVisibility = NSWindowTitleHidden;
		win.styleMask = win.styleMask | NSWindowStyleMaskFullSizeContentView;
		[[win standardWindowButton:NSWindowCloseButton] setHidden:NO];
		[[win standardWindowButton:NSWindowMiniaturizeButton] setHidden:NO];
		[[win standardWindowButton:NSWindowZoomButton] setHidden:NO];
		v.layer.frame = v.frame;
		ok = 1;
	});
	return ok;
}

// The app's activation: NSApplicationDidBecomeActive / DidResignActive,
// which Wails reported as events.Mac.ApplicationDidBecomeActive /
// ApplicationDidResignActive.
static void flintObserveActivation(void) {
	static dispatch_once_t once;
	dispatch_once(&once, ^{
		NSNotificationCenter *nc = [NSNotificationCenter defaultCenter];
		[nc addObserverForName:NSApplicationDidBecomeActiveNotification object:nil queue:nil usingBlock:^(NSNotification *n) {
			flintActiveChanged(1);
		}];
		[nc addObserverForName:NSApplicationDidResignActiveNotification object:nil queue:nil usingBlock:^(NSNotification *n) {
			flintActiveChanged(0);
		}];
	});
}

static int flintAppActive(void) {
	__block int active = 0;
	flintOnMain(^{ active = [NSApp isActive]; });
	return active;
}
*/
import "C"

import "sync"

// SetAppearance makes the app's chrome (title bar, menus, panels) follow
// theme ("dark", "light", anything else: the system's) and reports whether
// it is now dark. Not from the main thread's own callbacks: it waits for
// the main thread.
func SetAppearance(theme string) (dark bool, err error) {
	mode := C.int(0)
	switch theme {
	case "dark":
		mode = 1
	case "light":
		mode = 2
	}
	return C.flintSetAppearance(mode) != 0, nil
}

// SystemPrefersDark reports whether macOS uses the dark appearance; it
// needs no NSApp, so it may be called before the window exists.
func SystemPrefersDark() bool { return C.flintSystemPrefersDark() != 0 }

// TitlebarMetrics of the window of view (app.AppKitViewEvent.View), in
// points; zero when there is none.
func TitlebarMetrics(view uintptr) Titlebar {
	var h, x, y, w, bh C.double
	C.flintTitlebarMetrics(C.uintptr_t(view), &h, &x, &y, &w, &bh)
	return Titlebar{Height: float64(h), ButtonsLeft: float64(x), ButtonsTop: float64(y), ButtonWidth: float64(w), ButtonHeight: float64(bh)}
}

// UnifiedTitlebar puts the window's content under a transparent title bar
// with the traffic lights (flintUnifiedTitlebar).
//
// Gio re-applies its own style mask, title visibility and transparency
// whenever an option is set (app.Window.Option, e.g. app.Title, in
// gioui.org/app os_macos.go Configure), which undoes this: call it again
// after every Window.Option, from the window's goroutine after the call.
func UnifiedTitlebar(view uintptr) error {
	if C.flintUnifiedTitlebar(C.uintptr_t(view)) == 0 {
		return errNoWindow
	}
	return nil
}

var activation struct {
	sync.Mutex
	fn func(active bool)
}

// OnActivation calls fn, on the main thread, whenever the app becomes
// active (true) or inactive (false): what Flint's followForeground got from
// Wails' ApplicationDidBecomeActive / DidResignActive. fn must not block.
// A later call replaces fn.
func OnActivation(fn func(active bool)) error {
	activation.Lock()
	activation.fn = fn
	activation.Unlock()
	C.flintObserveActivation()
	return nil
}

// AppActive reports whether the app is the active one.
func AppActive() (bool, error) { return C.flintAppActive() != 0, nil }

func activeChanged(active bool) {
	activation.Lock()
	fn := activation.fn
	activation.Unlock()
	if fn != nil {
		fn(active)
	}
}
