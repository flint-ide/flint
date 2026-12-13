//go:build darwin

package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// rss returns the resident set size in MiB (ps); the peak is not available
// without cgo, so it is reported as 0.
func rss() (cur, peak float64) {
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		return 0, 0
	}
	kb, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil {
		return 0, 0
	}
	return kb / 1024, 0
}
