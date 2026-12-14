//go:build darwin && cgo

package platform

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework AppKit -framework UserNotifications

#include <stdlib.h>
#import <Foundation/Foundation.h>
#import <AppKit/AppKit.h>
#import <UserNotifications/UserNotifications.h>

// Ported from Wails v3.1.0 pkg/services/notifications/notifications_darwin.m
// (delegate, authorization, addNotificationRequest) and
// pkg/services/dock/dock_darwin.go (the badge), cut to what Flint used.
// The Go callbacks are in darwin_export.go.

extern void flintNoteResult(uintptr_t h, int ok, char *err);
extern void flintNoteClicked(char *ident, char *action, char *userInfoJSON);

@interface FlintNotesDelegate : NSObject <UNUserNotificationCenterDelegate>
@end

@implementation FlintNotesDelegate
// Show the banner also while Flint is in front, as Wails does.
- (void)userNotificationCenter:(UNUserNotificationCenter *)center
       willPresentNotification:(UNNotification *)notification
         withCompletionHandler:(void (^)(UNNotificationPresentationOptions options))completionHandler {
	UNNotificationPresentationOptions options = 0;
	if (@available(macOS 11.0, *)) {
		options = UNNotificationPresentationOptionList | UNNotificationPresentationOptionBanner | UNNotificationPresentationOptionSound;
	}
	completionHandler(options);
}

- (void)userNotificationCenter:(UNUserNotificationCenter *)center
didReceiveNotificationResponse:(UNNotificationResponse *)response
         withCompletionHandler:(void (^)(void))completionHandler {
	NSString *ident = response.notification.request.identifier ?: @"";
	NSString *action = response.actionIdentifier ?: @"";
	NSDictionary *info = response.notification.request.content.userInfo;
	NSString *json = @"{}";
	if (info != nil && [NSJSONSerialization isValidJSONObject:info]) {
		NSData *data = [NSJSONSerialization dataWithJSONObject:info options:0 error:nil];
		if (data != nil) {
			json = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
		}
	}
	flintNoteClicked((char *)[ident UTF8String], (char *)[action UTF8String], (char *)[json UTF8String]);
	completionHandler();
}
@end

static FlintNotesDelegate *flintNotesDelegate = nil;

// flintNoteAvailable: UNUserNotificationCenter needs macOS 11 here (as in
// Wails) and an app bundle: without a bundle identifier,
// currentNotificationCenter raises an exception.
static int flintNoteAvailable(void) {
	if (@available(macOS 11.0, *)) {
		return [[NSBundle mainBundle] bundleIdentifier] != nil;
	}
	return 0;
}

static void flintNoteInit(void) {
	static dispatch_once_t once;
	dispatch_once(&once, ^{
		flintNotesDelegate = [[FlintNotesDelegate alloc] init];
		[UNUserNotificationCenter currentNotificationCenter].delegate = flintNotesDelegate;
	});
}

static void flintNoteCheck(uintptr_t h) {
	[[UNUserNotificationCenter currentNotificationCenter] getNotificationSettingsWithCompletionHandler:^(UNNotificationSettings *settings) {
		flintNoteResult(h, settings.authorizationStatus == UNAuthorizationStatusAuthorized, NULL);
	}];
}

static void flintNoteRequest(uintptr_t h) {
	UNAuthorizationOptions opts = UNAuthorizationOptionAlert | UNAuthorizationOptionSound | UNAuthorizationOptionBadge;
	[[UNUserNotificationCenter currentNotificationCenter] requestAuthorizationWithOptions:opts completionHandler:^(BOOL granted, NSError *error) {
		if (error != nil) {
			flintNoteResult(h, 0, (char *)[[error localizedDescription] UTF8String]);
			return;
		}
		flintNoteResult(h, granted, NULL);
	}];
}

static void flintNoteSend(uintptr_t h, char *ident, char *title, char *body, char *dataJSON) {
	UNMutableNotificationContent *content = [[UNMutableNotificationContent alloc] init];
	content.title = [NSString stringWithUTF8String:title];
	content.body = [NSString stringWithUTF8String:body];
	content.sound = [UNNotificationSound defaultSound];
	NSData *data = [[NSString stringWithUTF8String:dataJSON] dataUsingEncoding:NSUTF8StringEncoding];
	id info = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
	if ([info isKindOfClass:[NSDictionary class]]) {
		content.userInfo = info;
	}
	UNNotificationRequest *req = [UNNotificationRequest requestWithIdentifier:[NSString stringWithUTF8String:ident] content:content trigger:nil];
	[[UNUserNotificationCenter currentNotificationCenter] addNotificationRequest:req withCompletionHandler:^(NSError *error) {
		if (error != nil) {
			flintNoteResult(h, 0, (char *)[[error localizedDescription] UTF8String]);
			return;
		}
		flintNoteResult(h, 1, NULL);
	}];
}

// flintSetBadge sets the Dock tile's badge (NULL removes it), on the main
// thread as AppKit wants; 0 when the app has no Dock icon.
static int flintSetBadge(const char *label) {
	__block int ok = 0;
	void (^set)(void) = ^{
		if ([NSApp activationPolicy] != NSApplicationActivationPolicyRegular) {
			return;
		}
		NSString *s = label != NULL ? [NSString stringWithUTF8String:label] : nil;
		[[NSApp dockTile] setBadgeLabel:s];
		[[NSApp dockTile] display];
		ok = 1;
	};
	if ([NSThread isMainThread]) {
		set();
	} else {
		dispatch_sync(dispatch_get_main_queue(), set);
	}
	return ok;
}
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime/cgo"
	"strconv"
	"sync"
	"time"
	"unsafe"
)

// noteResult is what a completion handler reports.
type noteResult struct {
	ok  bool
	err error
}

// noteWait calls start with a handle the completion handler answers on
// (flintNoteResult), and waits for it, at most timeout.
func noteWait(timeout time.Duration, start func(h C.uintptr_t)) (bool, error) {
	ch := make(chan noteResult, 1)
	h := cgo.NewHandle(ch)
	start(C.uintptr_t(h))
	select {
	case r := <-ch:
		h.Delete()
		return r.ok, r.err
	case <-time.After(timeout):
		// The handler may still answer: leak the handle rather than let it
		// find a deleted one.
		return false, errors.New("notifications: no answer from the notification center")
	}
}

type darwinNotifier struct{}

var (
	clickMu      sync.Mutex
	clickHandler func(Click)
)

func newNotifier(opts NotifierOptions) (notifierImpl, error) {
	if C.flintNoteAvailable() == 0 {
		return nil, errors.New("notifications need macOS 11 and an app bundle (a binary run outside Flint.app has none)")
	}
	C.flintNoteInit()
	clickMu.Lock()
	clickHandler = opts.OnClick
	clickMu.Unlock()
	return darwinNotifier{}, nil
}

func (darwinNotifier) authorized() (bool, error) {
	return noteWait(10*time.Second, func(h C.uintptr_t) { C.flintNoteCheck(h) })
}

func (darwinNotifier) requestAuthorization() (bool, error) {
	// The system's prompt waits for the user.
	return noteWait(10*time.Minute, func(h C.uintptr_t) { C.flintNoteRequest(h) })
}

var noteSeq struct {
	sync.Mutex
	n uint64
}

func (darwinNotifier) send(note Notification) error {
	id := note.ID
	if id == "" {
		noteSeq.Lock()
		noteSeq.n++
		id = "flint-note-" + strconv.FormatUint(noteSeq.n, 10)
		noteSeq.Unlock()
	}
	data, err := json.Marshal(note.Data)
	if err != nil || note.Data == nil {
		data = []byte("{}")
	}
	cid, ctitle, cbody, cdata := C.CString(id), C.CString(note.Title), C.CString(note.Body), C.CString(string(data))
	defer func() {
		for _, p := range []*C.char{cid, ctitle, cbody, cdata} {
			C.free(unsafe.Pointer(p))
		}
	}()
	ok, err := noteWait(10*time.Second, func(h C.uintptr_t) { C.flintNoteSend(h, cid, ctitle, cbody, cdata) })
	if err != nil {
		return fmt.Errorf("notifications: %w", err)
	}
	if !ok {
		return errors.New("notifications: not delivered")
	}
	return nil
}

func (darwinNotifier) close() error {
	clickMu.Lock()
	clickHandler = nil
	clickMu.Unlock()
	return nil
}

// noteClicked is a response from the delegate; only a click on the body
// (the default action) is a Click.
func noteClicked(ident, action, userInfo string) {
	if action != "com.apple.UNNotificationDefaultActionIdentifier" {
		return
	}
	var data map[string]string
	_ = json.Unmarshal([]byte(userInfo), &data)
	clickMu.Lock()
	h := clickHandler
	clickMu.Unlock()
	if h != nil {
		go h(Click{ID: ident, Data: data})
	}
}

// SetBadge shows count on the Dock icon; 0 or less removes it.
func SetBadge(count int) error {
	var label *C.char
	if count > 0 {
		label = C.CString(strconv.Itoa(count))
		defer C.free(unsafe.Pointer(label))
	}
	if C.flintSetBadge(label) == 0 {
		return errors.New("badge: the app has no Dock icon")
	}
	return nil
}
