//go:build !darwin && !linux

package clisock

import (
	"errors"
	"net"
)

// pinPeer cannot pin a process here: remote sessions are refused.
func pinPeer(*net.UnixConn, int) (Pinned, error) {
	return nil, errors.New("this system cannot pin the bridge's process")
}
