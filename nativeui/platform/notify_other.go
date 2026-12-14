//go:build !linux && !(darwin && cgo)

package platform

import "errors"

// Windows (and a darwin build without cgo, which Gio doesn't support):
// Wails showed WinRT toasts through go-toast and drew the taskbar badge as
// an overlay icon through COM (ITaskbarList3), neither of which nativeui's
// module graph has.
func newNotifier(NotifierOptions) (notifierImpl, error) {
	return nil, errors.Join(ErrUnsupported, errors.New("desktop notifications are not implemented on this system"))
}

// SetBadge is not available here: ErrUnsupported.
func SetBadge(int) error { return ErrUnsupported }
