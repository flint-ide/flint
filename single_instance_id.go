package main

import (
	"crypto/sha256"
	"encoding/hex"
)

// singleInstanceID names the instance of the config directory dir. On Linux
// it becomes a D-Bus bus name, whose elements may not start with a digit, so
// the hash goes after a letter: a hex hash starts with a digit 10 times in
// 16, and Flint then failed to start ("failed to initialize single instance
// manager"). The prefix is Flint's Linux application id,
// io.github.flint_ide.flint (the D-Bus specification discourages "-" in bus
// names). Until the native window it was Wails' default, com.wails.flint, so
// a Flint from before then and one from after don't find each other.
func singleInstanceID(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return "io.github.flint_ide.flint.i" + hex.EncodeToString(sum[:6])
}
