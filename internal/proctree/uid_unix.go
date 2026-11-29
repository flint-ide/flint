//go:build !windows

package proctree

import "os"

// CurrentUID is the id Parent reports for this user's processes.
func CurrentUID() uint32 { return uint32(os.Getuid()) }
