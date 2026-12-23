package chatimage

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestStoreKeepsPicturesPerChat(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "chat-images")
	s := New(dir)
	data := pngOf(t, picture(4, 2))
	img, err := s.Add("../chat a", data)
	if err != nil || img.Width != 4 || img.Height != 2 || !ids.MatchString(img.ID) {
		t.Fatalf("Add = %+v, %v", img, err)
	}
	if again, _ := s.Add("../chat a", data); again.ID != img.ID {
		t.Errorf("the same picture twice: %q and %q", img.ID, again.ID)
	}
	other, err := s.Add("chat b", data)
	if err != nil || other.ID == img.ID {
		t.Fatalf("another chat's copy = %+v, %v", other, err)
	}
	got, mime, err := s.Read(img.ID)
	if err != nil || mime != "image/png" || !bytes.Equal(got, data) {
		t.Fatalf("Read = %d bytes, %q, %v", len(got), mime, err)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{s.path(img.ID): 0o600, filepath.Dir(s.path(img.ID)): 0o700} {
			if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != want {
				t.Errorf("%s: %v, %v", path, fi.Mode(), err)
			}
		}
	}
	copied, err := s.Copy(img.ID, "copy of a")
	if err != nil || copied == img.ID {
		t.Fatalf("Copy = %q, %v", copied, err)
	}
	if err := s.Forget("../chat a"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Read(img.ID); !errors.Is(err, ErrGone) {
		t.Errorf("after Forget: %v", err)
	}
	if _, err := s.Copy(img.ID, "chat b"); !errors.Is(err, ErrGone) {
		t.Errorf("a copy of a picture that is gone: %v", err)
	}
	if got, _, err := s.Read(copied); err != nil || !bytes.Equal(got, data) {
		t.Errorf("the copy went with the chat it came from: %v", err)
	}
	if err := s.Remove(copied); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Read(other.ID); err != nil {
		t.Errorf("the other chat's picture went too: %v", err)
	}
	if err := s.Remove(other.ID); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("folders left behind: %v", left)
	}
	if err := s.Remove(other.ID); err != nil {
		t.Errorf("removing it twice: %v", err)
	}
}

func TestStoreTakesNoPaths(t *testing.T) {
	root := t.TempDir()
	s := New(filepath.Join(root, "chat-images"))
	outside := filepath.Join(root, "x.png")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "../x.png", "/etc/passwd", "0123456789abcdef/../../x.png", `0123456789abcdef\0123456789abcdef0123456789abcdef.png`} {
		if _, _, err := s.Read(id); !errors.Is(err, ErrGone) {
			t.Errorf("Read(%q) = %v", id, err)
		}
		if err := s.Remove(id); !errors.Is(err, ErrGone) {
			t.Errorf("Remove(%q) = %v", id, err)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error(err)
	}
}

func TestStoreDropsTheOldestPastItsBound(t *testing.T) {
	s := New(t.TempDir())
	var added []string
	var size int64
	for i, w := range []int{4, 8, 12} {
		img, err := s.Add("chat", pngOf(t, picture(w, 2)))
		if err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(time.Duration(i-10) * time.Hour)
		if err := os.Chtimes(s.path(img.ID), at, at); err != nil {
			t.Fatal(err)
		}
		fi, _ := os.Stat(s.path(img.ID))
		size += fi.Size()
		added = append(added, img.ID)
	}
	s.max = size // the next one is one too many
	last, err := s.Add("chat", pngOf(t, picture(16, 2)))
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range append(added, last.ID) {
		if _, _, err := s.Read(id); (err == nil) != (i > 0) {
			t.Errorf("picture %d: %v", i, err)
		}
	}
	s.max = 1 // even then the one just added stays
	img, err := s.Add("chat", pngOf(t, picture(20, 2)))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Read(img.ID); err != nil {
		t.Error(err)
	}
}

func TestHandler(t *testing.T) {
	s := New(t.TempDir())
	img, err := s.Add("chat", pngOf(t, picture(4, 2)))
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"GET", Route + img.ID, 200},
		{"GET", Route + "0123456789abcdef/0123456789abcdef0123456789abcdef.png", 404},
		{"GET", Route + "../settings.json", 404},
		{"POST", Route + img.ID, 405},
		{"GET", "/index.html", http.StatusTeapot},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(tc.method, "/", nil)
		r.URL.Path = tc.path
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.path, w.Code, tc.status)
		}
		if tc.status == 200 && (w.Header().Get("Content-Type") != "image/png" || w.Header().Get("X-Content-Type-Options") != "nosniff" ||
			w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Security-Policy") == "") {
			t.Errorf("headers = %v", w.Header())
		}
	}
}
