//go:build gio && !headless

package main

import (
	"errors"
	"testing"

	"flint/internal/update"
	nativeapp "flint/nativeui/app"
	"flint/nativeui/platform"
)

func init() {
	res := update.Result{Current: "v1.0.0", Latest: update.Release{Tag: "v1.1.0"}, Available: true}
	gioEventCases = append(gioEventCases,
		gioEventCase{eventFront, []any{FrontEvent{Front: false, Seq: 3}}, nativeapp.Front{Front: false, Seq: 3}},
		gioEventCase{eventQuestion, []any{QuestionEvent{ID: "q1", Title: "Allow?", Open: true}}, nativeapp.Question{ID: "q1", Title: "Allow?", Open: true}},
		gioEventCase{eventAlert, []any{AlertEvent{Title: "T", Body: "B", Tab: "chat:1", Kind: "error"}}, nativeapp.Alert{Title: "T", Body: "B", Tab: "chat:1", Kind: "error"}},
		gioEventCase{eventNotificationOpen, []any{"chat:1"}, nativeapp.NotificationOpen{Tab: "chat:1"}},
		gioEventCase{"update:available", []any{res}, nativeapp.UpdateAvailable{Result: res}},
		gioEventCase{"update:available", []any{&res}, nativeapp.UpdateAvailable{Result: res}},
		gioEventCase{eventFilesDropped, []any{[]DroppedPath{{Path: "/p", Dir: true}, {Path: "/p/a.go"}}},
			nativeapp.Dropped{Paths: []nativeapp.DroppedPath{{Path: "/p", Dir: true}, {Path: "/p/a.go"}}}},
		gioEventCase{eventMenuCheckTools, nil, nativeapp.CheckToolsRequest{}},
		gioEventCase{eventMenuCheckUpdates, nil, nativeapp.CheckUpdatesRequest{}},
		gioEventCase{eventMenuReportIssue, nil, nativeapp.ReportIssueRequest{}},
		gioEventCase{eventMenuShowLogs, nil, nativeapp.ShowLogsRequest{}},
		gioEventCase{eventMenuCopyDiagnostics, nil, nativeapp.CopyDiagnosticsRequest{}},
	)
	gioWantAreas = append(gioWantAreas, "platform")
}

// fakeAlertsOS is the platform notifier in tests.
type fakeAlertsOS struct {
	authorized, asked bool
	sent              []platform.Notification
}

func (f *fakeAlertsOS) Authorized() (bool, error) { return f.authorized, nil }
func (f *fakeAlertsOS) RequestAuthorization() (bool, error) {
	f.asked = true
	return f.authorized, nil
}
func (f *fakeAlertsOS) Send(n platform.Notification) error { f.sent = append(f.sent, n); return nil }
func (f *fakeAlertsOS) Close() error                       { return nil }

func TestGioAlertsAPI(t *testing.T) {
	os := &fakeAlertsOS{authorized: true}
	s := &AlertsAPI{app: &App{}, os: os}
	if err := s.Notify("Title", "token ghp_0123456789abcdefghijABCDEFGHIJ012345", "chat:1"); err != nil {
		t.Fatal(err)
	}
	if len(os.sent) != 1 || os.sent[0].Data["tab"] != "chat:1" || os.sent[0].ID != "flint-1" {
		t.Fatalf("sent %+v", os.sent)
	}
	if b := os.sent[0].Body; b == "token ghp_0123456789abcdefghijABCDEFGHIJ012345" {
		t.Error("secret not masked")
	}
	if st := s.Status(); st.State != notifyAllowed {
		t.Fatalf("status %+v", st)
	}
	os.authorized = false
	if err := s.Notify("a", "b", ""); !errors.Is(err, errNotAllowed) || !os.asked {
		t.Fatalf("denied: %v (asked %v)", err, os.asked)
	}
	if st := s.Status(); st.State != notifyDenied {
		t.Fatalf("status %+v", st)
	}

	// A notifier that can't start: unavailable, and Notify says why.
	off := &AlertsAPI{app: &App{}}
	err := errors.New("no session bus")
	off.startOnce.Do(func() {})
	off.startErr.Store(&err)
	if st := off.Status(); st.State != notifyUnavailable {
		t.Fatalf("status %+v", st)
	}
	if off.Notify("a", "b", "") == nil {
		t.Fatal("sent without a notifier")
	}

	// The badge: unsupported (Linux, Windows) is no error.
	var counts []int
	s.badge = func(n int) error { counts = append(counts, n); return platform.ErrUnsupported }
	if err := s.SetBadge(-1); err != nil || counts[0] != 0 {
		t.Fatalf("badge %v %v", err, counts)
	}
}

func TestGioSingleInstanceID(t *testing.T) {
	// The ID is one platform.ClaimInstance takes.
	in, err := platform.ClaimInstance(platform.InstanceOptions{ID: singleInstanceID("/x/config"), Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	_ = in.Close()
}
