package httpclient

import (
	"errors"
	"testing"

	"flint/internal/httpfile"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

func TestFailedAndFailurePrompt(t *testing.T) {
	if Failed(Cancelled, nil) || !Failed("refused", nil) || Failed("", &httpfile.Response{Status: 302}) || !Failed("", &httpfile.Response{Status: 404}) {
		t.Error("Failed")
	}
	want := "This HTTP request got a server error. Find out why and tell me how to fix the request or the code that serves it. Do not send requests that change data without asking me.\n\nR"
	if got := FailurePrompt("R", 503); got != want {
		t.Errorf("%q", got)
	}
	if got := FailurePrompt("R", 0); got[:25] != "This HTTP request failed." {
		t.Errorf("%q", got)
	}
}

func TestAskAgentAboutAFailure(t *testing.T) {
	s, h, f, a, _ := setup(t)
	var asks []agentreq.AskRequest
	h.Do(func() { shell.Subscribe(s.Bus, func(r agentreq.AskRequest) { asks = append(asks, r) }) })
	if available(s, h, "http.askAgent") {
		t.Fatal("available without a failure")
	}
	f.mu.Lock()
	f.sendErr = errors.New("connection refused")
	f.mu.Unlock()
	run(t, s, h, "http.send")
	h.Eventually(t, func() bool { return a.view(reqFile).err == "connection refused" })
	h.Do(func() { layoutTab(t, s) }) // draws the Ask agent button
	run(t, s, h, "http.askAgent")
	h.Eventually(t, func() bool { return len(asks) == 1 })
	if !f.called("AgentReport  connection refused") {
		t.Error(f.calls)
	}
	f.mu.Lock()
	tg := f.targets[len(f.targets)-1]
	f.mu.Unlock()
	if tg.Path != reqFile || tg.Text != reqText || tg.Line != 1 {
		t.Errorf("%+v", tg)
	}
	if r := asks[0]; r.Prompt != FailurePrompt("REPORT", 0) || r.Root != "/p" || r.Send {
		t.Errorf("%+v", r)
	}
	// A 404 response: its id and status.
	f.mu.Lock()
	f.sendErr = nil
	f.mu.Unlock()
	h.Do(func() {
		s.ActivateTab(files.TabID(reqFile))
		a.update(reqFile, func(v *fileView) { v.err, v.response = "", &httpfile.Response{ID: "r9", Status: 404} })
		a.AskAgent(reqFile, true)
	})
	h.Eventually(t, func() bool { return len(asks) == 2 })
	if r := asks[1]; r.Prompt != FailurePrompt("REPORT", 404) || !r.Send || !f.called("AgentReport r9 ") {
		t.Errorf("%+v %v", r, f.calls)
	}
}
