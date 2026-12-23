//go:build unix

package remote

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"flint/internal/remoteproto"
)

// A daemon that skips its own throttle gets at most one batch per
// languageEvery: the latest diagnostics per document and the latest status.
func TestLanguageFloodIsCoalesced(t *testing.T) {
	var mu sync.Mutex
	var got []LanguageEvent
	l, err := NewDaemonLink(DaemonConfig{Machine: testMachine(), Version: "test",
		OnLanguage: func(ev LanguageEvent) { mu.Lock(); got = append(got, ev); mu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	l.hello.Folders = []remoteproto.Folder{{Path: "/srv/a"}}

	send := func(method string, v any) {
		b, _ := json.Marshal(v)
		l.onLanguage(method, b)
	}
	const n = 2000
	start := time.Now()
	for i := 0; i < n; i++ {
		send(remoteproto.NotifyDiagnostics, remoteproto.DiagnosticsNotice{Folder: "/srv/a", Path: "a.go",
			Diagnostics: []remoteproto.Diagnostic{{Message: fmt.Sprint("d", i), Severity: 1}}})
		send(remoteproto.NotifyLSPStatus, remoteproto.StatusNotice{Folder: "/srv/a", Language: "go",
			State: remoteproto.StateRestricted, Message: fmt.Sprint("s", i)})
	}
	// One batch at once, one per languageEvery while the notices came (a busy machine takes longer), one after
	// them; a batch is the document's and the language's event.
	most := 2 * (2 + int(time.Since(start)/languageEvery))
	time.Sleep(3 * languageEvery)
	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 || len(got) > most {
		t.Fatalf("%d events for %d notices, want 1 to %d", len(got), 2*n, most)
	}
	var d, s string
	for _, ev := range got {
		if ev.Diagnostics != nil {
			d = ev.Diagnostics.Diagnostics[0].Message
		}
		if ev.Status != nil {
			s = ev.Status.Message
		}
	}
	if d != fmt.Sprint("d", n-1) || s != fmt.Sprint("s", n-1) {
		t.Errorf("latest state = %q, %q; want the last notices", d, s)
	}
}
