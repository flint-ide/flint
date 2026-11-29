package main

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"flint/internal/restore"
)

func newSessionAPI(t *testing.T) *SessionAPI {
	t.Helper()
	return &SessionAPI{app: &App{sessions: restore.New(filepath.Join(t.TempDir(), "sessions"))}, limit: testSessionLimit}
}

// testSessionLimit keeps the size logic's tests small: redacting a 4 MB
// session takes seconds, and minutes under -race. restore's own tests check
// MaxSize, TestSessionSizeLimit that Save uses it.
const testSessionLimit = 64 << 10

// captureLog sends the standard logger to a buffer for the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	w, flags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(w)
		log.SetFlags(flags)
	})
	return &buf
}

// doc is a session document whose one string is n bytes of fill.
func doc(fill string, n int, fitted string) string {
	s := `{"version":1,"active":-1,"tabs":[{"kind":"terminal","output":"` + strings.Repeat(fill, n/len(fill)) + `"}]`
	if fitted != "" {
		s += `,"fitted":` + fitted
	}
	return s + "}"
}

func TestSessionSave(t *testing.T) {
	const root = "/p/app"
	good := doc("x", 100, "")
	for _, tc := range []struct {
		name      string
		data      string
		wantSaved bool
		wantErr   bool
		check     func(t *testing.T, stored string)
	}{
		{name: "small", data: good, wantSaved: true},
		{name: "over the limit after redaction", data: doc("x", testSessionLimit, "")},
		{
			// 24 KB of <>& would be 144 KB with Go's default HTML escaping.
			name: "markup is not escaped", data: doc("<>&", 24_000, ""), wantSaved: true,
			check: func(t *testing.T, stored string) {
				if len(stored) > testSessionLimit || !strings.Contains(stored, "<>&<>&") || strings.Contains(stored, `\u003c`) {
					t.Errorf("stored %d bytes, escaped: %v", len(stored), strings.Contains(stored, `\u003c`))
				}
			},
		},
		{
			name: "credentials are redacted", data: doc("token ghp_abcdefghijklmnopqrstuvwxyz0123456789 ", 100, ""), wantSaved: true,
			check: func(t *testing.T, stored string) {
				if strings.Contains(stored, "ghp_abcdef") {
					t.Errorf("token kept: %s", stored)
				}
			},
		},
		{name: "invalid JSON", data: "{", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			captureLog(t)
			s := newSessionAPI(t)
			if _, err := s.Save(root, good); err != nil {
				t.Fatal(err)
			}
			before := s.Load(root)
			res, err := s.Save(root, tc.data)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v", err)
			}
			if res.Saved != tc.wantSaved || res.Limit != testSessionLimit {
				t.Errorf("result = %+v", res)
			}
			stored := s.Load(root)
			if !tc.wantSaved && stored != before {
				t.Errorf("a refused save changed the stored session (%d bytes)", len(stored))
			}
			if tc.wantSaved && res.Size != len(stored) {
				t.Errorf("size = %d, stored %d", res.Size, len(stored))
			}
			if tc.check != nil {
				tc.check(t, stored)
			}
		})
	}
}

func TestSessionSaveLogsOnce(t *testing.T) {
	const root = "/p/app"
	fitted := doc("x", 100, `{"chats":3,"terminals":5}`)
	plain := doc("x", 100, "")
	big := doc("x", testSessionLimit, "")
	shortened := regexp.MustCompile(`session: /p/app shortened to fit 4 MB: 3 chats, 5 terminals`)
	refused := regexp.MustCompile(`session: /p/app not saved: \d+ bytes, limit ` + strconv.Itoa(testSessionLimit) + `; the last saved session is kept`)
	for _, tc := range []struct {
		name          string
		saves         []string
		forgetAfter   int // index after which Forget is called; -1 never
		wantShortened int
		wantRefused   int
	}{
		{name: "plain saves log nothing", saves: []string{plain, plain}, forgetAfter: -1},
		{name: "shortened saves log once", saves: []string{fitted, fitted, fitted}, forgetAfter: -1, wantShortened: 1},
		{name: "a save without fit resets it", saves: []string{fitted, fitted, plain, fitted}, forgetAfter: -1, wantShortened: 2},
		{name: "refused saves log once", saves: []string{big, big, big}, forgetAfter: -1, wantRefused: 1},
		{name: "a refused save does not reset shortening", saves: []string{fitted, big, fitted}, forgetAfter: -1, wantShortened: 1, wantRefused: 1},
		{name: "a good save resets refusal", saves: []string{big, plain, big}, forgetAfter: -1, wantRefused: 2},
		{name: "Forget resets both", saves: []string{fitted, big, fitted, big}, forgetAfter: 1, wantShortened: 2, wantRefused: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLog(t)
			s := newSessionAPI(t)
			for i, data := range tc.saves {
				if _, err := s.Save(root, data); err != nil {
					t.Fatal(err)
				}
				if i == tc.forgetAfter {
					if err := s.Forget(root); err != nil {
						t.Fatal(err)
					}
				}
			}
			out := logs.String()
			if n := len(shortened.FindAllString(out, -1)); n != tc.wantShortened {
				t.Errorf("shortened logged %d times, want %d:\n%s", n, tc.wantShortened, out)
			}
			if n := len(refused.FindAllString(out, -1)); n != tc.wantRefused {
				t.Errorf("refused logged %d times, want %d:\n%s", n, tc.wantRefused, out)
			}
		})
	}
}

// Go's own bound is restore.MaxSize unless a test narrows it, and a test
// cannot widen it.
func TestSessionSizeLimit(t *testing.T) {
	for _, tc := range []struct{ limit, want int }{{0, restore.MaxSize}, {testSessionLimit, testSessionLimit}, {restore.MaxSize * 2, restore.MaxSize}} {
		if got := (&SessionAPI{limit: tc.limit}).sizeLimit(); got != tc.want {
			t.Errorf("limit %d: sizeLimit = %d, want %d", tc.limit, got, tc.want)
		}
	}
}

// The frontend fits the session to SESSION_LIMIT; it must be the limit Go enforces.
func TestSessionLimitMatchesFrontend(t *testing.T) {
	src, err := os.ReadFile("frontend/src/lib/sessionSnapshot.ts")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`export const SESSION_LIMIT = (\d+) << (\d+)`).FindSubmatch(src)
	if m == nil {
		t.Fatal("SESSION_LIMIT not found in sessionSnapshot.ts")
	}
	base, _ := strconv.Atoi(string(m[1]))
	shift, _ := strconv.Atoi(string(m[2]))
	if base<<shift != restore.MaxSize {
		t.Errorf("SESSION_LIMIT = %d, restore.MaxSize = %d", base<<shift, restore.MaxSize)
	}
}
