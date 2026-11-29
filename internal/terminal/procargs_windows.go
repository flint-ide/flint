//go:build windows

package terminal

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// maxCommandLine bounds a command line read from another process (the
// system's own limit is 32 KiB characters).
const maxCommandLine = 64 * 1024

// processArgs returns the argv of pid, from its command line
// (NtQueryInformationProcess, Windows 8.1 and later). A process of another
// user, or a protected one, cannot be opened: an error, as on Unix.
func processArgs(pid int) ([]string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	size := uint32(1024)
	for {
		buf := make([]byte, size)
		var need uint32
		err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), size, &need)
		switch err {
		case nil:
			us := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0]))
			return windows.DecomposeCommandLine(us.String())
		case windows.STATUS_INFO_LENGTH_MISMATCH, windows.STATUS_BUFFER_OVERFLOW, windows.STATUS_BUFFER_TOO_SMALL:
			if need <= size || need > maxCommandLine {
				return nil, errors.New("command line too long")
			}
			size = need
		default:
			return nil, err
		}
	}
}

// processCwd: reading another process's directory means reading its memory,
// which is fragile; a Windows tab keeps the folder it started in.
func processCwd(int) (string, error) {
	return "", errors.New("the folder of a process is not available on Windows")
}
