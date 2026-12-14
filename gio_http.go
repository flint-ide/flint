//go:build gio && !headless

package main

import (
	"flint/internal/httpfile"
	"flint/internal/workspace"
	httpclient "flint/nativeui/http"
)

// The HTTP client area (nativeui/http): requests of .http files sent from
// their editors, response tabs; on HTTPAPI, and WorkspaceAPI for "New HTTP
// Request File".

func init() {
	registerGioArea(gioArea{name: "http", order: 70, install: func(env *gioAreaEnv) func() {
		h, ok := gioService[*HTTPAPI](env)
		if !ok {
			return nil
		}
		ws, ok := gioService[*WorkspaceAPI](env)
		if !ok {
			return nil
		}
		httpclient.Install(env.shell, gioHTTP{h, ws})
		return nil // it works when a .http file opens
	}})
	gioEvent(eventHTTPAgent, func(e HTTPAgentResponse) any { return httpclient.AgentResponse{File: e.File, ID: e.ID} })
}

// gioHTTP is the area's Backend on HTTPAPI and WorkspaceAPI.
type gioHTTP struct {
	h  *HTTPAPI
	ws *WorkspaceAPI
}

func gioSendOptions(o httpclient.SendOptions) SendOptions {
	return SendOptions{FollowRedirects: o.FollowRedirects, TimeoutMs: o.TimeoutMs}
}

func (g gioHTTP) Outline(text string) httpfile.Outline           { return g.h.Outline(text) }
func (g gioHTTP) Environments(path string) ([]string, error)     { return g.h.Environments(path) }
func (g gioHTTP) Cancel(id string)                               { g.h.Cancel(id) }
func (g gioHTTP) History(path string) []httpfile.Response        { return g.h.History(path) }
func (g gioHTTP) Response(id string) (*httpfile.Response, error) { return g.h.Response(id) }
func (g gioHTTP) CurlOf(id string) (string, error)               { return g.h.CurlOf(id) }
func (g gioHTTP) ClearCookies(path string)                       { g.h.ClearCookies(path) }
func (g gioHTTP) SaveBody(id, name string) (string, error)       { return g.h.SaveBody(id, name) }
func (g gioHTTP) AgentReport(t httpfile.Target, responseID, errText string) (string, error) {
	return g.h.AgentReport(t, responseID, errText)
}
func (g gioHTTP) ListDir(path string) ([]workspace.Entry, error) { return g.ws.ListDir(path) }
func (g gioHTTP) CreateFile(dir, name string) (string, error)    { return g.ws.CreateFile(dir, name) }
func (g gioHTTP) WriteFile(path, content string) error           { return g.ws.WriteFile(path, content) }
func (g gioHTTP) Curl(t httpfile.Target, o httpclient.SendOptions) (string, error) {
	return g.h.Curl(t, gioSendOptions(o))
}

func (g gioHTTP) Send(id string, t httpfile.Target, o httpclient.SendOptions) (*httpfile.Response, error) {
	return g.h.Send(id, t, gioSendOptions(o))
}

var _ httpclient.Backend = gioHTTP{}
