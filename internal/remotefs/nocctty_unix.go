//go:build !windows

package remotefs

import "syscall"

// syscallNoCTTY keeps a file from becoming a terminal's controlling one.
const syscallNoCTTY = syscall.O_NOCTTY
