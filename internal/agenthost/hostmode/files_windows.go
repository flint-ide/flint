//go:build windows

package hostmode

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"flint/internal/winpipe"
)

func isReparsePoint(fi fs.FileInfo) bool {
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		return d.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
	}
	return fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

// descriptorOf reads path's owner and access list.
func descriptorOf(path string) (owner string, protected bool, aces []aceInfo, err error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", false, nil, err
	}
	o, _, err := sd.Owner()
	if err != nil || o == nil {
		return "", false, nil, fmt.Errorf("read the owner: %v", err)
	}
	control, _, _ := sd.Control()
	dacl, _, err := sd.DACL()
	if err != nil {
		return "", false, nil, fmt.Errorf("read the access list: %v", err)
	}
	if dacl != nil {
		for i := uint32(0); i < uint32(dacl.AceCount); i++ {
			var ace *windows.ACCESS_ALLOWED_ACE
			if err := windows.GetAce(dacl, i, &ace); err != nil {
				return "", false, nil, err
			}
			aces = append(aces, aceInfo{
				SID:   (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String(),
				Allow: ace.Header.AceType == windows.ACCESS_ALLOWED_ACE_TYPE,
			})
		}
	}
	return o.String(), control&windows.SE_DACL_PROTECTED != 0, aces, nil
}

// checkOwner refuses a link (a junction or symlink could point anywhere) and
// an object owned by someone else.
func checkOwner(path string, fi fs.FileInfo) error {
	if isReparsePoint(fi) {
		return fmt.Errorf("%s is a link", path)
	}
	user, err := winpipe.CurrentUser()
	if err != nil {
		return err
	}
	owner, _, _, err := descriptorOf(path)
	if err != nil {
		return fmt.Errorf("check %s: %w", path, err)
	}
	if err := checkDescriptorOwner(owner, user.String()); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func checkDescriptorOwner(owner, user string) error {
	return checkDescriptor(owner, true, []aceInfo{{user, true}}, user, false)
}

// checkPrivate refuses an object anyone else can open: its access list must
// allow only the user and SYSTEM (and, for the run directory, be protected).
func checkPrivate(path string, fi fs.FileInfo, isDir bool) error {
	if isReparsePoint(fi) {
		return fmt.Errorf("%s is a link", path)
	}
	user, err := winpipe.CurrentUser()
	if err != nil {
		return err
	}
	owner, protected, aces, err := descriptorOf(path)
	if err != nil {
		return fmt.Errorf("check %s: %w", path, err)
	}
	if err := checkDescriptor(owner, protected, aces, user.String(), isDir); err != nil {
		return fmt.Errorf("%s is not private: %w", path, err)
	}
	return nil
}

// repairPrivateDir gives the run directory a protected access list that
// allows only the user and SYSTEM, inherited by what is created inside (as
// chmod 0700 does on Unix), then checks that it took.
func repairPrivateDir(dir string, fi fs.FileInfo) error {
	user, err := winpipe.CurrentUser()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:PAI(A;OICI;FA;;;" + user.String() + ")(A;OICI;FA;;;SY)")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		return fmt.Errorf("make the run directory private: %w", err)
	}
	fi, err = lstat(dir)
	if err != nil {
		return err
	}
	return checkPrivate(dir, fi, true)
}

func lstat(path string) (fs.FileInfo, error) { return os.Lstat(path) }
