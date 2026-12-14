//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// instanceLock is a named mutex in the session's namespace, as Wails
// v3.1.0's windowsLock (pkg/application/single_instance_windows.go:
// CreateMutex "wails-app-<id>-sim"; ERROR_ALREADY_EXISTS means another
// instance). Windows drops it when the process ends.
type instanceLock struct{ h windows.Handle }

func acquireInstanceLock(_ string, id string) (instanceLock, bool, error) {
	name, err := windows.UTF16PtrFromString(`Local\flint-instance-` + id)
	if err != nil {
		return instanceLock{}, false, err
	}
	h, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return instanceLock{}, false, nil
	}
	if err != nil {
		return instanceLock{}, false, fmt.Errorf("single instance: CreateMutex: %w", err)
	}
	return instanceLock{h: h}, true, nil
}

func (l instanceLock) release() {
	if l.h != 0 {
		_ = windows.CloseHandle(l.h)
	}
}

// instanceDir is flint-instance in %LocalAppData%, which only this user
// (and administrators) can open, so only they can reach the socket.
func instanceDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("single instance: %w", err)
	}
	dir := filepath.Join(base, "flint-instance")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("single instance: %w", err)
	}
	return dir, nil
}
