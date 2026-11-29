//go:build windows

package proctree

// CurrentUID is the id Parent reports for this user's processes: SameUser.
func CurrentUID() uint32 { return SameUser }
