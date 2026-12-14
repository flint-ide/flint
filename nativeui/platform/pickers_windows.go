//go:build windows

package platform

import (
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The common file dialogs of comdlg32, called as gioui.org/x v0.10.3's
// explorer/explorer_windows.go does (the OPENFILENAMEW layout, the flags,
// a 64 Ki-character path buffer), plus the title, the folder, filters by
// their own names (Windows takes "*.png;*.jpg" patterns as they are, as
// Wails' convertFilters passes them) and CommDlgExtendedError to tell a
// cancel from a failure.
var (
	comdlg32               = windows.NewLazySystemDLL("comdlg32.dll")
	procGetOpenFileNameW   = comdlg32.NewProc("GetOpenFileNameW")
	procGetSaveFileNameW   = comdlg32.NewProc("GetSaveFileNameW")
	procCommDlgExtendedErr = comdlg32.NewProc("CommDlgExtendedError")
)

const (
	ofnOverwritePrompt = 0x00000002
	ofnNoChangeDir     = 0x00000008
	ofnPathMustExist   = 0x00000800
	ofnFileMustExist   = 0x00001000
	ofnExplorer        = 0x00080000
	ofnDontAddToRecent = 0x02000000

	pathChars = 65535

	coinitApartmentThreaded = 0x2
)

// openFileName is OPENFILENAMEW.
type openFileName struct {
	StructSize      uint32
	Owner           uintptr
	Instance        uintptr
	Filter          *uint16
	CustomFilter    *uint16
	MaxCustomFilter uint32
	FilterIndex     uint32
	File            *uint16
	MaxFile         uint32
	FileTitle       *uint16
	MaxFileTitle    uint32
	InitialDir      *uint16
	Title           *uint16
	Flags           uint32
	FileOffset      uint16
	FileExtension   uint16
	DefExt          *uint16
	CustData        uintptr
	FnHook          uintptr
	TemplateName    *uint16
	PvReserved      uintptr
	DwReserved      uint32
	FlagsEx         uint32
}

func pickFile(parent uintptr, title string, filters []FileFilter) (string, error) {
	return commonDialog(procGetOpenFileNameW, parent, title, "", "", filters,
		ofnFileMustExist|ofnPathMustExist|ofnNoChangeDir|ofnExplorer)
}

func pickSaveFile(parent uintptr, title, dir, name string) (string, error) {
	return commonDialog(procGetSaveFileNameW, parent, title, dir, name, nil,
		ofnOverwritePrompt|ofnPathMustExist|ofnNoChangeDir|ofnExplorer|ofnDontAddToRecent)
}

func commonDialog(proc *windows.LazyProc, parent uintptr, title, dir, name string, filters []FileFilter, flags uint32) (string, error) {
	if err := proc.Find(); err != nil {
		return "", err
	}
	// Shell extensions in the dialog want a single-threaded apartment, as
	// explorer's chooseFolder sets up.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, coinitApartmentThreaded); err == nil || err == syscall.Errno(1) /* S_FALSE */ {
		defer windows.CoUninitialize()
	}

	buf := make([]uint16, pathChars)
	if name != "" {
		n, err := windows.UTF16FromString(name)
		if err != nil {
			return "", err
		}
		copy(buf[:pathChars-1], n)
	}
	ofn := openFileName{
		Owner:   parent,
		File:    &buf[0],
		MaxFile: pathChars,
		Flags:   flags,
	}
	ofn.StructSize = uint32(unsafe.Sizeof(ofn))
	var err error
	if title != "" {
		if ofn.Title, err = windows.UTF16PtrFromString(title); err != nil {
			return "", err
		}
	}
	if dir != "" {
		if ofn.InitialDir, err = windows.UTF16PtrFromString(dir); err != nil {
			return "", err
		}
	}
	if f := filterString(filters); f != nil {
		ofn.Filter = &f[0]
		ofn.FilterIndex = 1
	}
	if r, _, _ := proc.Call(uintptr(unsafe.Pointer(&ofn))); r == 0 {
		if code, _, _ := procCommDlgExtendedErr.Call(); code != 0 {
			return "", fmt.Errorf("file dialog failed (CommDlgExtendedError %#x)", code)
		}
		return "", nil // cancelled
	}
	return windows.UTF16ToString(buf), nil
}

// filterString is the lpstrFilter list: "name\0pattern\0…\0\0", or nil for
// no filter.
func filterString(filters []FileFilter) []uint16 {
	var b strings.Builder
	for _, f := range filters {
		pat := strings.TrimSpace(f.Pattern)
		if pat == "" || strings.ContainsRune(pat, 0) || strings.ContainsRune(f.DisplayName, 0) {
			continue
		}
		name := f.DisplayName
		if name == "" {
			name = pat
		}
		b.WriteString(name + "\x00" + pat + "\x00")
	}
	if b.Len() == 0 {
		return nil
	}
	b.WriteString("\x00")
	return utf16.Encode([]rune(b.String()))
}
