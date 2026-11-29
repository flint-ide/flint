//go:build windows

package osfile

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// open opens path as itself (a reparse point is not followed) with access.
func open(path string, access uint32) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, &os.PathError{Op: "open", Path: path, Err: err}
	}
	h, err := windows.CreateFile(p, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return h, nil
}

// OpenRegular opens path read-only if, at the moment it is opened, it is a
// regular file and not a symbolic link, junction or other reparse point. The
// final component is opened as itself and judged by the handle's own
// attributes, so nothing can be swapped between a check and the open.
func OpenRegular(path string) (*os.File, error) {
	h, err := open(path, windows.GENERIC_READ)
	if err != nil {
		return nil, err
	}
	if t, err := windows.GetFileType(h); err != nil || t != windows.FILE_TYPE_DISK {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("%w: %s", ErrNotRegular, path) // a pipe or a device
	}
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		windows.CloseHandle(h)
		return nil, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if fi.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("%w: %s", ErrNotRegular, path)
	}
	return os.NewFile(uintptr(h), path), nil
}

// LinkCount is the number of hard links to the file at path (not following
// a final symbolic link).
func LinkCount(path string) (uint32, error) {
	h, err := open(path, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h)
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		return 0, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	return fi.NumberOfLinks, nil
}
