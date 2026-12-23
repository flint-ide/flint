//go:build windows

package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procSHFileOperation = windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW")

const (
	foDelete          = 3
	fofSilent         = 0x0004 // no progress window
	fofNoConfirmation = 0x0010
	fofAllowUndo      = 0x0040 // the Recycle Bin instead of deleting
	fofNoErrorUI      = 0x0400 // errors are returned and shown by Flint
	fofWantNukeWarn   = 0x4000 // ask before deleting what the bin can't take
)

// shFileOp is SHFILEOPSTRUCTW as 64-bit Windows lays it out.
type shFileOp struct {
	hwnd         windows.HWND
	fn           uint32
	from         *uint16
	to           *uint16
	flags        uint16
	aborted      int32
	nameMappings uintptr
	title        *uint16
}

// MoveToTrash moves path to the Recycle Bin. What the bin can't take is not
// deleted behind the user's back: Windows is told to ask first, and a network
// drive, which has no bin, is refused here.
func MoveToTrash(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(abs); err != nil {
		return err
	}
	if remoteDrive(abs) {
		return errors.New("it is on a network drive, which has no Recycle Bin; delete it in File Explorer")
	}
	from, err := windows.UTF16FromString(abs)
	if err != nil {
		return err
	}
	from = append(from, 0) // a list of names, ended by an empty one
	op := shFileOp{
		fn:    foDelete,
		from:  &from[0],
		flags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI | fofWantNukeWarn,
	}
	code, _, _ := procSHFileOperation.Call(uintptr(unsafe.Pointer(&op)))
	switch {
	case code != 0:
		return recycleError(uint32(code))
	case op.aborted != 0:
		return errors.New("cancelled")
	}
	return nil
}

func remoteDrive(abs string) bool {
	root, err := windows.UTF16PtrFromString(filepath.VolumeName(abs) + `\`)
	return err == nil && windows.GetDriveType(root) == windows.DRIVE_REMOTE
}

// recycleError explains SHFileOperation's result. Most of its codes are its
// own and mean something else as a system error; these are the shared ones a
// user can act on.
func recycleError(code uint32) error {
	switch e := syscall.Errno(code); e {
	case windows.ERROR_FILE_NOT_FOUND, windows.ERROR_PATH_NOT_FOUND, windows.ERROR_ACCESS_DENIED, windows.ERROR_SHARING_VIOLATION:
		return e
	}
	return fmt.Errorf("Windows could not move it to the Recycle Bin (code 0x%X)", code)
}
