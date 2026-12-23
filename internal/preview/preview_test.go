package preview

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMarkdownRendersGFM(t *testing.T) {
	html, err := Markdown("# Title\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n- [x] done\n\n~~gone~~ https://example.com\n\n```go\nx := 1\n```\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<h1 id="title">Title</h1>`, "<table>", `type="checkbox"`, "<del>gone</del>", `<a href="https://example.com">`, `class="language-go"`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in\n%s", want, html)
		}
	}
}

func TestMarkdownDropsRawHTMLAndDangerousLinks(t *testing.T) {
	html, err := Markdown("<script>alert(1)</script>\n\n<img src=x onerror=alert(1)>\n\n[click](javascript:alert(1)) [file](file:///etc/passwd)\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"<script", "onerror", "javascript:", "file:///"} {
		if strings.Contains(html, bad) {
			t.Errorf("unsafe %q kept in\n%s", bad, html)
		}
	}
}

func TestReadImageStaysInsideRoots(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	png := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 32))
	if err := os.WriteFile(filepath.Join(root, "a.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.png"), filepath.Join(root, "link.png")); err != nil {
		t.Fatal(err)
	}

	img, err := ReadImage(filepath.Join(root, "a.png"), []string{root})
	if err != nil || img.Mime != "image/png" || !strings.HasPrefix(img.DataURL, "data:image/png;base64,") {
		t.Fatalf("img %+v err %v", img, err)
	}
	for _, p := range []string{filepath.Join(outside, "secret.png"), filepath.Join(root, "link.png"), filepath.Join(root, "..", filepath.Base(outside), "secret.png")} {
		if _, err := ReadImage(p, []string{root}); !errors.Is(err, ErrOutside) {
			t.Errorf("%s: err = %v, want ErrOutside", p, err)
		}
	}
	if _, err := ReadImage(filepath.Join(root, "a.txt"), []string{root}); err == nil {
		t.Error("non-image accepted")
	}
	// A tab the user opened reads the image wherever it is, but still only images and files.
	if img, err := ReadOpenedImage(filepath.Join(outside, "secret.png")); err != nil || !strings.HasPrefix(img.DataURL, "data:image/png;base64,") {
		t.Errorf("opened image outside: img %+v err %v", img, err)
	}
	if _, err := ReadOpenedImage(filepath.Join(root, "a.txt")); err == nil {
		t.Error("opened non-image accepted")
	}
	if _, err := ReadOpenedImage("a.png"); err == nil {
		t.Error("opened relative path accepted")
	}
	if err := os.Mkdir(filepath.Join(root, "dir.png"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadOpenedImage(filepath.Join(root, "dir.png")); err == nil {
		t.Error("opened directory accepted")
	}
}

func TestReadImageCapsSize(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "big.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxImageBytes + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	img, err := ReadImage(path, []string{root})
	if err != nil || !img.TooLarge || img.DataURL != "" {
		t.Fatalf("img %+v err %v", img, err)
	}
}

func TestRemoteImagesWaitForTheUser(t *testing.T) {
	html, err := MarkdownBlockingRemote("![pixel](https://tracker.example/p.gif?id=1) ![local](img/a.png)")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, `<img src="https://`) || !strings.Contains(html, `data-remote-src="https://tracker.example/p.gif?id=1"`) {
		t.Errorf("remote image would load:\n%s", html)
	}
	if !strings.Contains(html, `src="img/a.png"`) {
		t.Errorf("local image lost:\n%s", html)
	}
}

func TestGivenImage(t *testing.T) {
	picture := func(w, h int) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	small := picture(3, 2)
	// The header alone says how large it is: nothing is drawn.
	huge := bytes.Clone(small)
	binary.BigEndian.PutUint32(huge[16:], 50_000)
	binary.BigEndian.PutUint32(huge[20:], 50_000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	for _, c := range []struct {
		name     string
		data     []byte
		mime     string
		tooLarge bool
		err      string
	}{
		{"shots/a.png", small, "image/png", false, ""},
		{"a.jpg", small, "image/png", false, ""},
		{"a.png", huge, "image/png", true, ""},
		{"a.png", []byte("<html><script>"), "", false, "a.png holds no image"},
		{"a.svg", []byte("<svg><script>1</script></svg>"), "image/svg+xml", false, ""},
		{"a.txt", small, "", false, "not an image"},
	} {
		img, err := GivenImage(c.name, c.data)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		if err != nil || img.Mime != c.mime || img.TooLarge != c.tooLarge || (img.DataURL == "") != c.tooLarge {
			t.Errorf("%s: %+v, %v", c.name, img, err)
		}
	}
}
