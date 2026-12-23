package filehistory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func cause(kind string) Version { return Version{Cause: Cause{Kind: kind}} }

func add(t *testing.T, s *Store, path, text string, v Version) {
	t.Helper()
	if ok, err := s.Add(path, []byte(text), v); err != nil || !ok {
		t.Fatalf("Add(%s, %q) = %v, %v", path, text, ok, err)
	}
}

// texts are path's versions, newest first ("-" for a deletion).
func texts(t *testing.T, s *Store, path string) []string {
	t.Helper()
	list, err := s.Versions(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, v := range list {
		if v.Deleted {
			out = append(out, "-")
			continue
		}
		data, err := s.Text(v)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(data))
	}
	return out
}

func want(t *testing.T, got []string, exp ...string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(exp, "|") {
		t.Errorf("versions = %q, want %q", got, exp)
	}
}

func newStore(t *testing.T) (*Store, string) {
	return New(filepath.Join(t.TempDir(), "file-history")), filepath.Join(t.TempDir(), "a.txt")
}

func TestVersions(t *testing.T) {
	s, a := newStore(t)
	want(t, texts(t, s, a))
	add(t, s, a, "one", cause(Before))
	add(t, s, a, "two", cause(You))
	if ok, err := s.Add(a, []byte("two"), cause(Outside)); ok || err != nil {
		t.Errorf("the same text again = %v, %v", ok, err)
	}
	if ok, err := s.AddDeleted(a, "", cause(Outside)); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, _ := s.AddDeleted(a, "", cause(Outside)); ok {
		t.Error("a deleted file was deleted again")
	}
	if ok, _ := s.AddDeleted(a+"x", "", cause(Outside)); ok {
		t.Error("a file without a history was recorded as deleted")
	}
	add(t, s, a, "two", cause(Outside)) // back with the text it had
	want(t, texts(t, s, a), "two", "-", "two", "one")

	list, _ := s.Versions(a)
	if v, err := s.Version(a, list[3].ID); err != nil || v.Cause.Kind != Before {
		t.Errorf("Version = %+v, %v", v, err)
	}
	if _, err := s.Version(a, "nope"); !errors.Is(err, ErrNoVersion) {
		t.Errorf("an unknown version: %v", err)
	}
	if last, ok := s.Last(a); !ok || last.ID != list[0].ID {
		t.Errorf("Last = %+v, %v", last, ok)
	}
}

func TestTextsAreStoredOnceAndPrivately(t *testing.T) {
	s, a := newStore(t)
	add(t, s, a, "same", cause(You))
	add(t, s, a+"2", "same", cause(You))
	blobs := 0
	err := filepath.WalkDir(s.dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s is open to others: %v", p, info.Mode())
		}
		if strings.Contains(p, "blobs") && !d.IsDir() {
			blobs++
		}
		return nil
	})
	if err != nil || blobs != 1 {
		t.Errorf("%d texts stored, %v", blobs, err)
	}
	if u, err := s.Usage(); err != nil || u.Files != 2 || u.Bytes == 0 {
		t.Errorf("Usage = %+v, %v", u, err)
	}
}

func TestRenameKeepsTheHistory(t *testing.T) {
	s, a := newStore(t)
	b, c := a+".b", a+".c"
	add(t, s, a, "one", cause(You))
	add(t, s, b, "one", Version{From: a})
	if _, err := s.AddDeleted(a, b, cause(You)); err != nil {
		t.Fatal(err)
	}
	add(t, s, a, "another file", cause(You)) // the old name is used again
	add(t, s, c, "two", Version{From: b})
	want(t, texts(t, s, c), "two", "one", "one")
	want(t, texts(t, s, a), "another file", "-", "one")
}

// The clock may not tell the move from what is written to the old name next.
func TestRenameWithinOneMillisecond(t *testing.T) {
	s, a := newStore(t)
	b := a + ".b"
	at := func(v Version) Version { v.Time, v.Seen = 1000, 1000; return v }
	add(t, s, a, "one", at(cause(You)))
	add(t, s, b, "one", at(Version{From: a}))
	if _, err := s.AddDeleted(a, b, at(cause(You))); err != nil {
		t.Fatal(err)
	}
	add(t, s, a, "another file", at(cause(You)))
	want(t, texts(t, s, b), "one", "one")
}

func TestDamage(t *testing.T) {
	s, a := newStore(t)
	add(t, s, a, "one", cause(You))
	// A crash in the middle of a line, and lines that are not versions.
	f, err := os.OpenFile(s.listPath(a), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("{}\nnonsense\n" + `{"id":"x","path":"/a","hash":"../../etc/passwd"}` + "\n" + `{"id":"12","pa`); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if last, ok := s.Last(a); !ok || last.Hash != Hash([]byte("one")) {
		t.Errorf("Last after a torn line = %+v, %v", last, ok)
	}
	add(t, s, a, "two", cause(You))
	want(t, texts(t, s, a), "two", "one")

	v, _ := s.Last(a)
	for name, data := range map[string]string{"empty": "", "cut off": "\x1f\x8b", "another text": ""} {
		if name == "another text" {
			b, err := os.ReadFile(s.blobs.path(Hash([]byte("one"))))
			if err != nil {
				t.Fatal(err)
			}
			data = string(b)
		}
		if err := os.WriteFile(s.blobs.path(v.Hash), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Text(v); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}

// Two stores on one folder are two Flint processes.
func TestSeveralProcesses(t *testing.T) {
	dir, file := t.TempDir(), filepath.Join(t.TempDir(), "a")
	var wg sync.WaitGroup
	for p := range 4 {
		s := New(dir)
		wg.Go(func() {
			for i := range 20 {
				if _, err := s.Add(file, []byte{byte('a' + p), byte('a' + i)}, cause(You)); err != nil {
					t.Error(err)
				}
				if i%5 == 0 {
					if err := s.Prune(context.Background(), Limits{Age: time.Hour, Versions: 100, Bytes: 1 << 30}, time.Now()); err != nil {
						t.Error(err)
					}
				}
			}
		})
	}
	wg.Wait()
	if n := len(texts(t, New(dir), file)); n != 80 {
		t.Errorf("%d versions, want 80", n)
	}
}

func TestPrune(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	day := 24 * time.Hour
	at := func(days int) Version {
		ms := now.Add(-time.Duration(days) * day).UnixMilli()
		return Version{Time: ms, Seen: ms}
	}
	limits := Limits{Age: 10 * day, Versions: 3, Bytes: 1 << 30}
	prune := func(t *testing.T, s *Store, l Limits) {
		t.Helper()
		if err := s.Prune(context.Background(), l, now); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("age counts from the replacement", func(t *testing.T) {
		s, a := newStore(t)
		if err := os.WriteFile(a, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		add(t, s, a, "1", at(40))
		add(t, s, a, "2", at(30))
		add(t, s, a, "3", at(5)) // "2" was there until 5 days ago
		prune(t, s, limits)
		want(t, texts(t, s, a), "3", "2")
		if _, err := os.Stat(s.blobs.path(Hash([]byte("1")))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the text of a dropped version is still there: %v", err)
		}
	})
	t.Run("the newest version stays while the file does", func(t *testing.T) {
		s, a := newStore(t)
		if err := os.WriteFile(a, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		add(t, s, a, "1", at(40))
		add(t, s, a+"gone", "2", at(40))
		add(t, s, a+"deleted", "3", at(40))
		if _, err := s.AddDeleted(a+"deleted", "", at(5)); err != nil {
			t.Fatal(err)
		}
		prune(t, s, limits)
		want(t, texts(t, s, a), "1")
		want(t, texts(t, s, a+"gone"))
		want(t, texts(t, s, a+"deleted"), "-", "3")
	})
	t.Run("count", func(t *testing.T) {
		s, a := newStore(t)
		for _, x := range []string{"1", "2", "3", "4", "5"} {
			add(t, s, a, x, at(1))
		}
		prune(t, s, limits)
		want(t, texts(t, s, a), "5", "4", "3")
	})
	t.Run("size", func(t *testing.T) {
		s, a := newStore(t)
		add(t, s, a, "a1", at(9))
		add(t, s, a+"b", "b1", at(8))
		add(t, s, a, "a2", at(7))
		add(t, s, a+"b", "b2", at(1))
		// Two lists and four texts are 6 blocks; 5 leave room for 4.
		prune(t, s, Limits{Age: 10 * day, Versions: 9, Bytes: 5 * block})
		want(t, texts(t, s, a), "a2")
		want(t, texts(t, s, a+"b"), "b2")
	})
	t.Run("nothing recorded", func(t *testing.T) {
		s, _ := newStore(t)
		prune(t, s, limits)
		if _, err := os.Stat(s.dir); !errors.Is(err, os.ErrNotExist) {
			t.Error("Prune made the folder")
		}
	})
	t.Run("clear", func(t *testing.T) {
		s, a := newStore(t)
		add(t, s, a, "1", at(1))
		if err := s.Clear(); err != nil {
			t.Fatal(err)
		}
		want(t, texts(t, s, a))
		add(t, s, a, "2", at(1))
		want(t, texts(t, s, a), "2")
	})
}

func TestWithin(t *testing.T) {
	s, a := newStore(t)
	dir := filepath.Dir(a)
	for _, p := range []string{"x/2", "x/1", "xy/3"} {
		add(t, s, filepath.Join(dir, filepath.FromSlash(p)), p, cause(You))
	}
	got, err := s.Within(filepath.Join(dir, "x"))
	if err != nil || len(got) != 2 || filepath.Base(got[0].Path) != "1" || filepath.Base(got[1].Path) != "2" {
		t.Errorf("Within = %+v, %v", got, err)
	}
}
