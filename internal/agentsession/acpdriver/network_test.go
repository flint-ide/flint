package acpdriver

import (
	"testing"

	"flint/internal/agentsession"
)

// A custom agent declares no hosts: the user adds its provider.
func TestNoDefaultNetworkHosts(t *testing.T) {
	var d any = New(Options{})
	if _, ok := d.(agentsession.NetworkHosts); ok {
		t.Error("a custom ACP agent declares network hosts")
	}
}
