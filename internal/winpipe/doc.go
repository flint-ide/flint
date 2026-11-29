// Package winpipe is a local stream between two processes of one user on
// Windows: a named pipe whose security descriptor admits only that user (and
// SYSTEM), whose peer is identified by the kernel, and which looks like a
// net.Listener and a net.Conn so the background host and the command line
// keep their protocol. Only the Windows implementation does anything; the
// descriptor and the peer check, which are pure, build everywhere so their
// tests run everywhere. See docs/design/windows.md.
package winpipe
