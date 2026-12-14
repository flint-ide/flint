package main

import (
	"crypto/sha256"
	"encoding/hex"
)

// singleInstanceID names the instance of the config directory dir. On Linux
// it becomes a D-Bus bus name, whose elements may not start with a digit, so
// the hash goes after a letter: a hex hash starts with a digit 10 times in
// 16, and Flint then failed to start ("failed to initialize single instance
// manager").
func singleInstanceID(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return "com.wails.flint.i" + hex.EncodeToString(sum[:6])
}
