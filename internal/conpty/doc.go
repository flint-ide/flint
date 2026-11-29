// Package conpty runs a program in a Windows pseudo-console (ConPTY, Windows
// 10 1809 and later) inside a job object of its own, for Flint's terminals:
// what creack/pty is on macOS and Linux. Only the Windows implementation does
// anything; the environment block and the process list type, which have no
// Windows calls in them, build everywhere so their tests run everywhere.
// See docs/design/windows.md.
package conpty
