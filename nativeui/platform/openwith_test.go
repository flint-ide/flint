//go:build !windows

package platform

import (
	"net/url"
	"testing"
)

func TestOpenedFile(t *testing.T) {
	for raw, want := range map[string]string{
		"file:///Users/me/a%20b.go":   "/Users/me/a b.go",
		"file://localhost/tmp/x/../y": "/tmp/y",
		"file:///tmp/dir/":            "/tmp/dir",
		"https://example.com/a":       "",
		"file://otherhost/tmp/a":      "",
		"flint://install?id=x":        "",
		"file:relative":               "",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := OpenedFile(u)
		if got != want || ok != (want != "") {
			t.Errorf("%s: %q %v, want %q", raw, got, ok, want)
		}
	}
	if _, ok := OpenedFile(nil); ok {
		t.Error("nil URL")
	}
}
