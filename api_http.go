package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"flint/internal/httpfile"
)

// HTTPAPI runs requests from .http / .rest files (like IntelliJ's HTTP Client).
// Requests are only ever sent by Send, i.e. an explicit user action. Nothing here
// logs headers, bodies or environment values.
type HTTPAPI struct {
	app *App
}

// SendOptions are the response tab's toggles.
type SendOptions struct {
	FollowRedirects bool `json:"followRedirects"`
	// TimeoutMs overrides the 30 s default (0 = default); "# @timeout" wins over it.
	TimeoutMs int `json:"timeoutMs"`
}

// Outline lists the requests and parse errors of a file's text (gutter ▶ and error marks).
func (h *HTTPAPI) Outline(text string) httpfile.Outline {
	return httpfile.OutlineOf(text)
}

// Environments lists the environments of http-client(.private).env.json next to path.
func (h *HTTPAPI) Environments(path string) ([]string, error) {
	return httpfile.Environments(path)
}

// Send sends the request at target.Line under id (for Cancel) and waits for the response.
func (h *HTTPAPI) Send(id string, target httpfile.Target, opts SendOptions) (*httpfile.Response, error) {
	target.Roots = h.app.projectRoots()
	p, err := httpfile.Prepare(target, time.Now)
	if err != nil {
		return nil, err
	}
	return h.app.http.Send(h.app.ctx, id, target.Path, p, httpfile.Options{
		FollowRedirects: opts.FollowRedirects,
		Timeout:         time.Duration(opts.TimeoutMs) * time.Millisecond,
	})
}

// Cancel aborts a running Send.
func (h *HTTPAPI) Cancel(id string) {
	h.app.http.Cancel(id)
}

// History lists the kept responses of a file (newest first, without bodies).
func (h *HTTPAPI) History(path string) []httpfile.Response {
	return h.app.http.History(path)
}

// Response returns a kept response with its body.
func (h *HTTPAPI) Response(id string) (*httpfile.Response, error) {
	r, ok := h.app.http.Response(id)
	if !ok {
		return nil, errResponseGone
	}
	return r, nil
}

// CurlOf returns the request behind a kept response as a curl command.
func (h *HTTPAPI) CurlOf(id string) (string, error) {
	curl, ok := h.app.http.CurlOf(id)
	if !ok {
		return "", errResponseGone
	}
	return curl, nil
}

// Curl renders the request at target.Line as a curl command without sending it.
func (h *HTTPAPI) Curl(target httpfile.Target, opts SendOptions) (string, error) {
	target.Roots = h.app.projectRoots()
	p, err := httpfile.Prepare(target, time.Now)
	if err != nil {
		return "", err
	}
	return httpfile.Curl(p, opts.FollowRedirects && !p.NoRedirect), nil
}

// AgentReport describes a failed exchange for an agent's chat draft: the
// request at target.Line as written (variables not substituted: the
// environment's values never go along), the environment's name, and the kept
// response responseID or, without one, the error errText. When the request
// at that line no longer is the one the response came from (the file was
// edited), it is looked up by its key, and the response is described alone
// when it is gone. Without target.Text (the file is not open in an editor and
// nothing was sent from it) the file is read from disk; when that fails too,
// the report says the request's text is unavailable.
func (h *HTTPAPI) AgentReport(target httpfile.Target, responseID, errText string) (string, error) {
	var resp *httpfile.Response
	if responseID != "" {
		r, ok := h.app.http.Response(responseID)
		if !ok {
			return "", errResponseGone
		}
		resp = r
	}
	haveText := target.Text != ""
	if !haveText && target.Path != "" {
		if data, err := readAgentHTTPFile(target.Path); err == nil {
			target.Text, haveText = string(data), true
		}
	}
	file := httpfile.Parse(target.Text)
	var req *httpfile.Request
	if r, err := file.RequestAt(target.Line); err == nil {
		req = &r
	} else if resp == nil && errText == "" && haveText {
		return "", err
	}
	if resp != nil && (req == nil || httpfile.KeyOf(*req) != resp.Key) {
		req = nil // lines moved, or another request is there now: find it by its key
		for i := range file.Requests {
			if httpfile.KeyOf(file.Requests[i]) == resp.Key {
				req = &file.Requests[i]
				break
			}
		}
	}
	if !haveText && resp == nil && errText == "" {
		return "", errors.New("the request's text is unavailable")
	}
	return httpfile.AgentReport(req, target.Env, resp, errText, haveText), nil
}

// maxAgentHTTPFile bounds the .http file AgentReport reads from disk.
const maxAgentHTTPFile = 4 << 20

// readAgentHTTPFile is a .http file's content, if it is a regular .http or
// .rest file of at most maxAgentHTTPFile bytes: no other file is read for an agent.
func readAgentHTTPFile(path string) ([]byte, error) {
	if ext := strings.ToLower(filepath.Ext(path)); ext != ".http" && ext != ".rest" {
		return nil, fmt.Errorf("%s is not a .http file", filepath.Base(path))
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxAgentHTTPFile {
		return nil, fmt.Errorf("%s is not a .http file of at most %d MB", filepath.Base(path), maxAgentHTTPFile>>20)
	}
	return os.ReadFile(path)
}

// ClearCookies forgets the cookies collected for a file.
func (h *HTTPAPI) ClearCookies(path string) {
	h.app.http.ClearCookies(path)
}

// SaveBody asks where to save a kept response's whole body and writes it there.
// Returns the chosen path ("" when the dialog was cancelled).
func (h *HTTPAPI) SaveBody(id, suggestedName string) (string, error) {
	body, ok := h.app.http.Body(id)
	if !ok {
		return "", errResponseGone
	}
	path, err := h.app.pickSaveFile("Save response body", filepath.Base(suggestedName))
	if err != nil || path == "" {
		return "", err
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		return "", fmt.Errorf("save response body: %w", err)
	}
	return path, nil
}

var errResponseGone = errors.New("this response is no longer kept in memory; send the request again")
