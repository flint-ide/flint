package sandbox

import (
	"runtime"
	"testing"
)

func TestCheckUnconfined(t *testing.T) {
	err := CheckUnconfined()
	if runtime.GOOS == "windows" {
		if err == nil {
			t.Fatal("agents may run on Windows before there is a sandbox or a warning")
		}
		return
	}
	if err != nil {
		t.Errorf("CheckUnconfined() = %v on %s", err, runtime.GOOS)
	}
}
