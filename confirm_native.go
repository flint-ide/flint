//go:build !server || headless

package main

// serverBuild is false: Go shows the native dialog (or asks on the console)
// and reads the answer.
const serverBuild = false
