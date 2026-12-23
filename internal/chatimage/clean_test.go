package chatimage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

// secret stands for everything the tests put into metadata.
const secret = "GPS 52.2297N 21.0122E"

// picture is 4x2 pixels: red on the left half, blue on the right.
func picture(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{200, 0, 0, 255}
			if x >= w/2 {
				c = color.RGBA{0, 0, 200, 255}
			}
			img.Set(x, y, c)
		}
	}
	return img
}

func pngOf(t testing.TB, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jpegOf(t testing.TB, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func gifOf(t testing.TB) []byte {
	t.Helper()
	frame := func(c color.Color) *image.Paletted {
		p := image.NewPaletted(image.Rect(0, 0, 4, 2), color.Palette{color.Black, c})
		p.SetColorIndex(1, 1, 1)
		return p
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{frame(color.White), frame(color.Opaque)}, Delay: []int{5, 5}}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func pngChunk(kind, body string) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	out = append(append(out, kind...), body...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[4:]))
}

func segment(marker byte, body string) []byte {
	return append(binary.BigEndian.AppendUint16([]byte{0xff, marker}, uint16(len(body)+2)), body...)
}

// exif is an EXIF body with an orientation, followed by the secret.
func exif(orientation uint16) string {
	b := []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00")
	b = append(b, 0x12, 0x01, 3, 0, 1, 0, 0, 0)
	b = binary.LittleEndian.AppendUint16(b, orientation)
	return string(b) + "\x00\x00\x00\x00\x00\x00" + secret
}

// insert puts extra into data at index at.
func insert(data []byte, at int, extra ...[]byte) []byte {
	out := append([]byte{}, data[:at]...)
	for _, e := range extra {
		out = append(out, e...)
	}
	return append(out, data[at:]...)
}

func riff(chunks ...string) []byte {
	out := []byte("RIFF\x00\x00\x00\x00WEBP")
	for i := 0; i+1 < len(chunks); i += 2 {
		out = binary.LittleEndian.AppendUint32(append(out, chunks[i]...), uint32(len(chunks[i+1])))
		out = append(out, chunks[i+1]...)
		if len(chunks[i+1])%2 == 1 {
			out = append(out, 0)
		}
	}
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	return out
}

func TestCleanTakesTheMetadataOut(t *testing.T) {
	const afterIHDR = 8 + 25
	vp8l := "\x2f\x03\x40\x00\x00pixels" // 4x2
	vp8x := "\x2c\x00\x00\x00\x03\x00\x00\x01\x00\x00"
	for name, tc := range map[string]struct {
		data []byte
		want Info
	}{
		"png": {append(insert(pngOf(t, picture(4, 2)), afterIHDR, pngChunk("tEXt", "Comment\x00"+secret), pngChunk("eXIf", secret), pngChunk("iTXt", secret), pngChunk("tIME", "1234567")), secret...),
			Info{"png", 4, 2}},
		"jpeg": {append(insert(jpegOf(t, picture(4, 2)), 2, segment(0xe0, "JFIF\x00"+secret), segment(0xe1, exif(1)), segment(0xe2, secret), segment(0xed, secret), segment(0xfe, secret)), secret...),
			Info{"jpg", 4, 2}},
		"gif": {append(insert(gifOf(t), 13, []byte("\x21\xfe\x15"+secret+"\x00"), []byte("\x21\xff\x0bXMP DataXMP\x15"+secret+"\x00")), secret...),
			Info{"gif", 4, 2}},
		"webp":          {append(riff("VP8L", vp8l, "EXIF", secret, "XMP ", secret), secret...), Info{"webp", 4, 2}},
		"extended webp": {riff("VP8X", vp8x, "ICCP", secret, "VP8L", vp8l, "EXIF", secret, "junk", secret), Info{"webp", 4, 2}},
		"lossy webp":    {riff("VP8 ", "\x00\x00\x00\x9d\x01\x2a\x04\x00\x02\x00pixels", "EXIF", secret), Info{"webp", 4, 2}},
	} {
		t.Run(name, func(t *testing.T) {
			if !bytes.Contains(tc.data, []byte(secret)) {
				t.Fatal("the test's picture holds no metadata")
			}
			out, info, err := Clean(tc.data)
			if err != nil || info != tc.want {
				t.Fatalf("Clean = %+v, %v, want %+v", info, err, tc.want)
			}
			if bytes.Contains(out, []byte(secret)) || bytes.Contains(out, []byte("Exif")) {
				t.Error("metadata is left")
			}
			again, _, err := Clean(out)
			if err != nil || !bytes.Equal(again, out) {
				t.Errorf("a clean picture changed when cleaned again: %v", err)
			}
		})
	}
}

func TestCleanKeepsThePixelsAndTheAnimation(t *testing.T) {
	src := pngOf(t, picture(4, 2))
	if out, _, err := Clean(src); err != nil || !bytes.Equal(out, src) {
		t.Errorf("a PNG without metadata changed: %v", err)
	}
	src = gifOf(t)
	out, _, err := Clean(src)
	if err != nil {
		t.Fatal(err)
	}
	g, err := gif.DecodeAll(bytes.NewReader(out))
	if err != nil || len(g.Image) != 2 || g.Delay[1] != 5 || g.LoopCount != 0 {
		t.Errorf("animation = %+v, %v", g, err)
	}
	// An extended WebP no longer claims the metadata it lost.
	out, _, _ = Clean(riff("VP8X", "\x2c\x00\x00\x00\x03\x00\x00\x01\x00\x00", "VP8L", "\x2f\x03\x40\x00\x00", "EXIF", "x"))
	if len(out) < 21 || out[20] != 0 {
		t.Errorf("flags of the extended header = %x", out)
	}
}

func TestCleanTurnsAJPEGLikeItsMetadataSays(t *testing.T) {
	src := jpegOf(t, picture(64, 32)) // red left, blue right
	red := func(c color.Color) bool { r, _, b, _ := c.RGBA(); return r > b }
	for orientation, want := range map[uint16]struct {
		w, h       int
		redAt, blu image.Point
	}{
		1: {64, 32, image.Pt(4, 16), image.Pt(60, 16)},
		2: {64, 32, image.Pt(60, 16), image.Pt(4, 16)},
		3: {64, 32, image.Pt(60, 16), image.Pt(4, 16)},
		4: {64, 32, image.Pt(4, 16), image.Pt(60, 16)},
		5: {32, 64, image.Pt(16, 4), image.Pt(16, 60)},
		6: {32, 64, image.Pt(16, 4), image.Pt(16, 60)},
		7: {32, 64, image.Pt(16, 60), image.Pt(16, 4)},
		8: {32, 64, image.Pt(16, 60), image.Pt(16, 4)},
	} {
		out, info, err := Clean(insert(src, 2, segment(0xe1, exif(orientation))))
		if err != nil || info != (Info{"jpg", want.w, want.h}) {
			t.Fatalf("orientation %d: %+v, %v", orientation, info, err)
		}
		img, err := jpeg.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatal(err)
		}
		if !red(img.At(want.redAt.X, want.redAt.Y)) || red(img.At(want.blu.X, want.blu.Y)) {
			t.Errorf("orientation %d: the picture is not turned right", orientation)
		}
	}
}

func TestCleanRefuses(t *testing.T) {
	good := pngOf(t, picture(4, 2))
	huge := bytes.Clone(good)
	binary.BigEndian.PutUint32(huge[16:], 9000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	many := bytes.Clone(good) // within MaxEdge on both sides, too many pixels
	binary.BigEndian.PutUint32(many[16:], 7000)
	binary.BigEndian.PutUint32(many[20:], 7000)
	binary.BigEndian.PutUint32(many[29:], crc32.ChecksumIEEE(many[12:29]))
	jpg := jpegOf(t, picture(4, 2))
	for name, tc := range map[string]struct {
		data []byte
		want error
	}{
		"nothing":           {nil, ErrFormat},
		"svg":               {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), ErrFormat},
		"text named .png":   {[]byte("hello"), ErrFormat},
		"bmp":               {[]byte("BM\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"), ErrFormat},
		"too many bytes":    {append(bytes.Clone(good), make([]byte, MaxBytes)...), ErrTooLarge},
		"too long a side":   {huge, ErrTooLarge},
		"too many pixels":   {many, ErrTooLarge},
		"cut png":           {good[:len(good)-20], errBroken},
		"png head only":     {good[:8], errBroken},
		"png without data":  {append(bytes.Clone(good[:33]), pngChunk("IEND", "")...), errBroken},
		"cut jpeg":          {jpg[:len(jpg)-10], errBroken},
		"jpeg head only":    {jpg[:4], errBroken},
		"cut gif":           {gifOf(t)[:30], errBroken},
		"gif head only":     {[]byte("GIF89a"), errBroken},
		"webp, no picture":  {riff("EXIF", "x"), errBroken},
		"webp, header only": {riff("VP8X", "\x00\x00\x00\x00\x03\x00\x00\x01\x00\x00"), errBroken},
		"cut webp":          {riff("VP8L", "\x2f\x03\x40\x00\x00pixels")[:26], errBroken},
	} {
		if out, _, err := Clean(tc.data); !errors.Is(err, tc.want) || out != nil {
			t.Errorf("%s: %d bytes, %v, want %v", name, len(out), err, tc.want)
		}
	}
}

func FuzzClean(f *testing.F) {
	f.Add(pngOf(f, picture(4, 2)))
	f.Add(insert(jpegOf(f, picture(4, 2)), 2, segment(0xe1, exif(6))))
	f.Add(gifOf(f))
	f.Add(riff("VP8X", "\x2c\x00\x00\x00\x03\x00\x00\x01\x00\x00", "VP8L", "\x2f\x03\x40\x00\x00", "EXIF", "x"))
	f.Fuzz(func(t *testing.T, data []byte) {
		out, info, err := Clean(data)
		if err == nil && (len(out) == 0 || len(out) > MaxBytes || info.Width <= 0 || info.Height <= 0 || info.Mime() == "") {
			t.Errorf("%d bytes, %+v", len(out), info)
		}
	})
}
