//go:build gio && !headless

package main

import httpclient "flint/nativeui/http"

func init() {
	gioEventCases = append(gioEventCases,
		gioEventCase{eventHTTPAgent, []any{HTTPAgentResponse{File: "/p/a.http", ID: "r1"}}, httpclient.AgentResponse{File: "/p/a.http", ID: "r1"}},
		gioEventCase{eventHTTPAgent, []any{&HTTPAgentResponse{File: "/p/b.rest", ID: "r2"}}, httpclient.AgentResponse{File: "/p/b.rest", ID: "r2"}},
	)
	gioWantAreas = append(gioWantAreas, "http")
}
