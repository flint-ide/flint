package main

import (
	"crypto/sha256"
	"encoding/hex"
)

// singleInstanceID names the instance of the config directory dir. It names
// the single-instance socket (nativeui/platform: <dir>/<id>.sock), whose path
// macOS limits to 103 bytes under a $TMPDIR of about 50, so it is kept short.
// It is also a valid D-Bus bus name, as it had to be under Wails: no element
// starts with a digit, so the hash goes after a letter. Until the native
// window it was com.wails.flint.i<hash>, so a Flint from before then and one
// from after don't find each other.
func singleInstanceID(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return "flint.i" + hex.EncodeToString(sum[:6])
}
