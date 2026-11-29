//go:build windows

package claude

import (
	"strings"
	"testing"

	"flint/internal/agentsession"
)

func TestBuildEnvDropsALowerCaseTokenOnWindows(t *testing.T) {
	t.Setenv("flint_mcp_token", "stale")
	env := buildEnv(nil, `C:\work`, &agentsession.MCPServer{Token: "fresh"})
	n := 0
	for _, kv := range env {
		if k, v, _ := strings.Cut(kv, "="); strings.EqualFold(k, agentsession.MCPTokenEnv) {
			n++
			if v != "fresh" {
				t.Errorf("%s survived: %s", k, v)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d token variables", n)
	}
}
