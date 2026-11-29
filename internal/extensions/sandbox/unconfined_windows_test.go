//go:build windows

package sandbox

import (
	"errors"
	"testing"
)

func TestWindowsRefusalNamesWindows(t *testing.T) {
	if !errors.Is(CheckUnconfined(), ErrNoWindowsSandbox) {
		t.Error("CheckUnconfined is not ErrNoWindowsSandbox")
	}
}
