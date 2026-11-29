//go:build unix

package proctree

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// pidGone: the process does not exist (or is a zombie nobody reaped yet,
// as in a container without an init).
func pidGone(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return true
	}
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	s := string(raw)
	i := strings.LastIndexByte(s, ')')
	return i >= 0 && strings.HasPrefix(strings.TrimSpace(s[i+1:]), "Z")
}
