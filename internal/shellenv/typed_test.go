package shellenv

import (
	"runtime"
	"strings"
	"testing"
)

func TestCheckTypedAgent(t *testing.T) {
	err := CheckTypedAgent()
	if runtime.GOOS == "windows" {
		if err == nil || !strings.Contains(err.Error(), "start the agent in a chat") {
			t.Errorf("Windows must refuse with the way out: %v", err)
		}
		return
	}
	if err != nil {
		t.Errorf("CheckTypedAgent() = %v on %s", err, runtime.GOOS)
	}
}
