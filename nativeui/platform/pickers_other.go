//go:build !linux && !windows && !(darwin && cgo)

package platform

func pickFile(uintptr, string, []FileFilter) (string, error) { return "", ErrUnsupported }

func pickSaveFile(uintptr, string, string, string) (string, error) { return "", ErrUnsupported }
