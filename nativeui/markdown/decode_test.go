package markdown

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"golang.org/x/image/bmp"
)

// An 8×4 lossless WebP: green top row, red below (made with libwebp).
const tinyWebP = "UklGRiIAAABXRUJQVlA4TBUAAAAvB8AAAA/wj/9BHp75jzTMf0T/wwEA"

func gradient(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 20), G: uint8(y * 20), B: 90, A: 255})
		}
	}
	return img
}

func TestDecodeFormats(t *testing.T) {
	img := gradient(12, 7)
	var pngB, jpgB, gifB, bmpB bytes.Buffer
	if err := png.Encode(&pngB, img); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&jpgB, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&gifB, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := bmp.Encode(&bmpB, img); err != nil {
		t.Fatal(err)
	}
	webp, _ := base64.StdEncoding.DecodeString(tinyWebP)
	for _, c := range []struct {
		name string
		data []byte
		w, h int
	}{
		{"a.png", pngB.Bytes(), 12, 7},
		{"a.jpg", jpgB.Bytes(), 12, 7},
		{"a.gif", gifB.Bytes(), 12, 7},
		{"a.bmp", bmpB.Bytes(), 12, 7},
		{"a.webp", webp, 8, 4},
		{"wrong-extension.txt", pngB.Bytes(), 12, 7}, // the content decides
	} {
		got, err := DecodeImage(c.data, c.name)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if b := got.Bounds(); b.Dx() != c.w || b.Dy() != c.h {
			t.Errorf("%s: %v, want %d×%d", c.name, b, c.w, c.h)
		}
	}
	w, _ := DecodeImage(webp, "a.webp")
	if r, g, _, _ := w.At(0, 0).RGBA(); g>>8 != 255 || r != 0 {
		t.Errorf("webp pixel (0,0) = r%d g%d, want green", r>>8, g>>8)
	}
	if r, _, _, _ := w.At(0, 2).RGBA(); r>>8 != 200 {
		t.Errorf("webp pixel (0,2) red = %d, want 200", r>>8)
	}
}

func TestDecodeRejects(t *testing.T) {
	for _, c := range []struct {
		name string
		data string
		want error
	}{
		{"a.svg", `<svg xmlns="http://www.w3.org/2000/svg"/>`, ErrUnsupported},
		{"noext", `<?xml version="1.0"?><svg/>`, ErrUnsupported},
		{"a.png", "not an image", nil},
		{"a.png", "", nil},
	} {
		_, err := DecodeImage([]byte(c.data), c.name)
		if err == nil || (c.want != nil && !errors.Is(err, c.want)) {
			t.Errorf("DecodeImage(%q, %q) error = %v", c.data, c.name, err)
		}
	}
}

// A small PNG whose header claims a huge canvas must be refused before it is
// decoded.
func TestDecodeRefusesHugeCanvas(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, gradient(2, 2)); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	// IHDR: 8 byte signature, 4 length, 4 "IHDR", then width, height, … crc.
	binary.BigEndian.PutUint32(data[16:], 100000)
	binary.BigEndian.PutUint32(data[20:], 100000)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	if _, err := DecodeImage(data, "huge.png"); err == nil {
		t.Error("a 100000×100000 image was accepted")
	}
}

func TestDecodeICO(t *testing.T) {
	// Entry 1: PNG, 16×16. Entry 2: 32-bit DIB 4×2 (the larger-area PNG wins).
	var p bytes.Buffer
	png.Encode(&p, gradient(16, 16))
	ico := func(w, h int, data []byte) []byte {
		var b bytes.Buffer
		binary.Write(&b, binary.LittleEndian, [3]uint16{0, 1, 1})
		b.Write([]byte{byte(w), byte(h), 0, 0, 1, 0, 32, 0})
		binary.Write(&b, binary.LittleEndian, uint32(len(data)))
		binary.Write(&b, binary.LittleEndian, uint32(22))
		b.Write(data)
		return b.Bytes()
	}
	got, err := DecodeImage(ico(16, 16, p.Bytes()), "x.ico")
	if err != nil || got.Bounds().Dx() != 16 {
		t.Errorf("PNG icon: %v %v", got, err)
	}
	// DIB: BITMAPINFOHEADER 40 bytes, height doubled, 32 bpp bottom-up BGRA, AND mask.
	var d bytes.Buffer
	binary.Write(&d, binary.LittleEndian, uint32(40))
	binary.Write(&d, binary.LittleEndian, int32(4))
	binary.Write(&d, binary.LittleEndian, int32(4)) // 2 rows ×2
	binary.Write(&d, binary.LittleEndian, uint16(1))
	binary.Write(&d, binary.LittleEndian, uint16(32))
	d.Write(make([]byte, 24))
	row := func(b, g, r, a byte) []byte { return bytes.Repeat([]byte{b, g, r, a}, 4) }
	d.Write(row(0, 0, 255, 255)) // bottom row: red (stored first)
	d.Write(row(255, 0, 0, 255)) // top row: blue
	d.Write(make([]byte, 8))     // AND mask, unused with an alpha channel
	got, err = DecodeImage(ico(4, 2, d.Bytes()), "x.ico")
	if err != nil {
		t.Fatalf("DIB icon: %v", err)
	}
	if r, _, b, _ := got.At(0, 0).RGBA(); b>>8 != 255 || r != 0 {
		t.Errorf("top row should be blue, got r%d b%d", r>>8, b>>8)
	}
	if r, _, b, _ := got.At(0, 1).RGBA(); r>>8 != 255 || b != 0 {
		t.Errorf("second row should be red")
	}
	// Truncated and unsupported.
	if _, err := DecodeImage([]byte{0, 0, 1, 0, 1, 0}, "x.ico"); err == nil {
		t.Error("truncated ico accepted")
	}
	var d8 bytes.Buffer
	binary.Write(&d8, binary.LittleEndian, uint32(40))
	binary.Write(&d8, binary.LittleEndian, int32(4))
	binary.Write(&d8, binary.LittleEndian, int32(8))
	binary.Write(&d8, binary.LittleEndian, uint16(1))
	binary.Write(&d8, binary.LittleEndian, uint16(8)) // 8 bpp palette
	d8.Write(make([]byte, 24+1024+64))
	if _, err := DecodeImage(ico(4, 4, d8.Bytes()), "x.ico"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("8 bpp ICO error = %v, want ErrUnsupported", err)
	}
}
