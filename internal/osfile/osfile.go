// Package osfile is the small part of file identity that differs per system:
// opening a file only if it is a regular file and not a link, and counting
// hard links. Feature code uses it instead of reaching for syscall.
package osfile

import "errors"

// ErrNotRegular is returned by OpenRegular for a symbolic link, a directory
// or any other file that is not a regular file.
var ErrNotRegular = errors.New("not a regular file")
