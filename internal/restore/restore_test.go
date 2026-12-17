package restore

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "sessions"))
	if got, err := s.Load("/p/a"); err != nil || got != "" {
		t.Fatalf("empty store: %q, %v", got, err)
	}
	if err := s.Save("/p/a", `{"tabs":[1,2]}`); err != nil {
		t.Fatal(err)
	}
	if err := s.Save("/p/b", `{"tabs":[]}`); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Load("/p/a"); got != `{"tabs":[1,2]}` {
		t.Errorf("a = %q", got)
	}
	if got, _ := s.Load("/p/b"); got != `{"tabs":[]}` {
		t.Errorf("b = %q", got)
	}
	info, err := os.Stat(s.path("/p/a"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v, %v", info.Mode(), err)
	}
	if err := s.Forget("/p/a"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Load("/p/a"); got != "" {
		t.Errorf("after Forget = %q", got)
	}
	if err := s.Forget("/p/a"); err != nil {
		t.Errorf("second Forget: %v", err)
	}
}

func TestSaveLoadWithoutProject(t *testing.T) {
	s := New(t.TempDir())
	const session = `{"tabs":[{"kind":"file","path":"/notes/a.md"}]}`
	if err := s.Save("", session); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Load(""); err != nil || got != session {
		t.Fatalf("files without a project: %q, %v", got, err)
	}
	if got, err := s.Load("/project"); err != nil || got != "" {
		t.Fatalf("project session: %q, %v", got, err)
	}
}

func TestSaveRejectsBadInput(t *testing.T) {
	s := New(t.TempDir())
	for name, tc := range map[string][2]string{
		"relative root": {"p", `{}`},
		"invalid json":  {"/p", `{`},
		"too large":     {"/p", `"` + strings.Repeat("x", MaxSize) + `"`},
	} {
		if err := s.Save(tc[0], tc[1]); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestLoadIgnoresOtherRoot(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Save("/p/a", `{}`); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(s.path("/p/a"))
	if err := os.WriteFile(s.path("/p/a"), []byte(strings.Replace(string(data), `"/p/a"`, `"/p/other"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Load("/p/a"); err != nil || got != "" {
		t.Errorf("foreign file: %q, %v", got, err)
	}
}

func TestRefusedSaveKeepsLastGoodFile(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Save("/p/a", `{"tabs":["good"]}`); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(s.path("/p/a"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"just over the limit": `"` + strings.Repeat("x", MaxSize-1) + `"`,
		"far over the limit":  `"` + strings.Repeat("y", 2*MaxSize) + `"`,
	} {
		err := s.Save("/p/a", data)
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: err = %v, want ErrTooLarge", name, err)
		}
		after, _ := os.ReadFile(s.path("/p/a"))
		if string(after) != string(before) {
			t.Errorf("%s: the saved file changed", name)
		}
		if got, _ := s.Load("/p/a"); got != `{"tabs":["good"]}` {
			t.Errorf("%s: Load = %.40q", name, got)
		}
	}
	// Exactly at the limit is still saved.
	if err := s.Save("/p/a", `"`+strings.Repeat("z", MaxSize-2)+`"`); err != nil {
		t.Errorf("at the limit: %v", err)
	}
}
