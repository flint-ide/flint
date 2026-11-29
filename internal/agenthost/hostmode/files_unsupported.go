//go:build !unix && !windows

package hostmode

import "io/fs"

func checkOwner(string, fs.FileInfo) error         { return errUnsupported }
func checkPrivate(string, fs.FileInfo, bool) error { return errUnsupported }
func repairPrivateDir(string, fs.FileInfo) error   { return errUnsupported }
