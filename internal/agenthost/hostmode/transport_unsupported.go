//go:build !unix && !windows

package hostmode

import (
	"context"
	"net"
)

func currentSID() string { return "" }

func listenAddr(string) (net.Listener, error) { return nil, errUnsupported }

func dialAddr(context.Context, string) (net.Conn, error) { return nil, errUnsupported }

func checkPeer(net.Conn) error { return errUnsupported }

func peerPID(net.Conn) (int, error) { return 0, errUnsupported }

func removeSocket(string) {}
