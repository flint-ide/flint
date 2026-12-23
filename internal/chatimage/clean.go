// Package chatimage keeps the pictures of agent chats (docs/design/chat-images.md):
// what the user pastes, drops or picks in a message, and what an agent's tool
// returned. Clean checks a picture by its content and takes its metadata out;
// Store keeps it in a private, bounded folder under a reference, so events and
// saved sessions carry the reference and never the bytes.
package chatimage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
)

// Bounds of one picture. The page scales what the user attaches below them
// before it sends it (frontend/src/lib/chatImages.ts).
const (
	// MaxBytes is what every engine's API takes: 5 MB as base64.
	MaxBytes = 3_750_000
	// MaxEdge is the longest side the model APIs accept.
	MaxEdge = 8000
	// maxPixels bounds what decoding a picture takes (4 bytes each).
	maxPixels = 25_000_000
)

// Errors of Clean.
var (
	ErrFormat   = errors.New("not a PNG, JPEG, GIF or WebP image")
	ErrTooLarge = fmt.Errorf("the image is too large: at most %.1f MB, %d pixels a side and %d megapixels", MaxBytes/1e6, MaxEdge, maxPixels/1_000_000)
	errBroken   = errors.New("the image is damaged")
)

// Info describes a cleaned picture.
type Info struct {
	Ext           string // "png", "jpg", "gif" or "webp"
	Width, Height int
}

// mimes are the formats an image may have, by Info.Ext.
var mimes = map[string]string{"png": "image/png", "jpg": "image/jpeg", "gif": "image/gif", "webp": "image/webp"}

// Mime is the picture's MIME type.
func (i Info) Mime() string { return mimes[i.Ext] }

// Clean returns data without its metadata (EXIF with its GPS position, XMP,
// comments, color profiles, anything after the picture's end) and what it is,
// told by its content. Pixels are not touched, except that a JPEG whose
// metadata says it is to be turned is turned: without the metadata nobody
// would know.
func Clean(data []byte) ([]byte, Info, error) {
	if len(data) > MaxBytes {
		return nil, Info{}, ErrTooLarge
	}
	var out []byte
	var info Info
	var decode func(b []byte) (image.Image, error)
	turn := 1
	switch {
	case bytes.HasPrefix(data, pngSignature):
		info.Ext, out = "png", cleanPNG(data)
		decode = func(b []byte) (image.Image, error) { return png.Decode(bytes.NewReader(b)) }
	case bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		info.Ext = "jpg"
		out, turn = cleanJPEG(data)
		decode = func(b []byte) (image.Image, error) { return jpeg.Decode(bytes.NewReader(b)) }
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		info.Ext, out = "gif", cleanGIF(data)
		decode = func(b []byte) (image.Image, error) { return gif.Decode(bytes.NewReader(b)) }
	case len(data) > 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		info.Ext = "webp"
		// The standard library has no WebP decoder: its size is read here,
		// and whoever shows it decodes it.
		out, info.Width, info.Height = cleanWebP(data)
	default:
		return nil, Info{}, ErrFormat
	}
	if out == nil {
		return nil, Info{}, errBroken
	}
	if decode != nil {
		c, _, err := image.DecodeConfig(bytes.NewReader(out))
		if err != nil {
			return nil, Info{}, errBroken
		}
		info.Width, info.Height = c.Width, c.Height
	}
	if info.Width <= 0 || info.Height <= 0 {
		return nil, Info{}, errBroken
	}
	if info.Width > MaxEdge || info.Height > MaxEdge || info.Width*info.Height > maxPixels {
		return nil, Info{}, ErrTooLarge
	}
	if decode == nil {
		return out, info, nil
	}
	// A picture that cannot be decoded would be refused by the model's API,
	// with every later message of the conversation that holds it.
	img, err := decode(out)
	if err != nil {
		return nil, Info{}, errBroken
	}
	if turn == 1 {
		return out, info, nil
	}
	img = turned(img, turn)
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 92}); err != nil {
		return nil, Info{}, err
	}
	if b.Len() > MaxBytes {
		return nil, Info{}, ErrTooLarge
	}
	info.Width, info.Height = img.Bounds().Dx(), img.Bounds().Dy()
	return b.Bytes(), info, nil
}

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// pngKept are the chunks that make the picture: its pixels, transparency,
// plain color values and the frames of an animation.
var pngKept = map[string]bool{
	"IHDR": true, "PLTE": true, "IDAT": true, "IEND": true, "tRNS": true, "gAMA": true, "cHRM": true, "sRGB": true,
	"sBIT": true, "acTL": true, "fcTL": true, "fdAT": true,
}

func cleanPNG(data []byte) []byte {
	out := append(make([]byte, 0, len(data)), pngSignature...)
	for rest := data[len(pngSignature):]; len(rest) >= 12; {
		n := uint64(binary.BigEndian.Uint32(rest)) + 12 // length, type, CRC
		if n > uint64(len(rest)) {
			return nil
		}
		kind := string(rest[4:8])
		if pngKept[kind] {
			out = append(out, rest[:n]...)
		}
		if kind == "IEND" {
			return out
		}
		rest = rest[n:]
	}
	return nil
}

// cleanJPEG keeps the segments that make the picture, and Adobe's (it says how
// the colors are stored). turn is the EXIF orientation, 1 for none.
func cleanJPEG(data []byte) (out []byte, turn int) {
	turn = 1
	out = append(make([]byte, 0, len(data)), data[:2]...)
	for i := 2; ; {
		for i < len(data) && data[i] == 0xff && i+1 < len(data) && data[i+1] == 0xff {
			i++ // fill bytes
		}
		if i+2 > len(data) || data[i] != 0xff {
			return nil, 1
		}
		marker := data[i+1]
		if marker == 0xd9 {
			return append(out, 0xff, 0xd9), turn // what follows is not the picture
		}
		if i+4 > len(data) {
			return nil, 1
		}
		end := i + 2 + int(binary.BigEndian.Uint16(data[i+2:]))
		if end < i+4 || end > len(data) {
			return nil, 1
		}
		body := data[i+4 : end]
		switch {
		case marker == 0xe1:
			if o := exifOrientation(body); o != 1 {
				turn = o
			}
		case marker == 0xee && len(body) == 12 && string(body[:5]) == "Adobe":
			out = append(out, data[i:end]...)
		case marker >= 0xe0 && marker <= 0xef, marker == 0xfe:
		default:
			out = append(out, data[i:end]...)
		}
		i = end
		if marker != 0xda {
			continue
		}
		// The scan's data runs to the next marker that is not one of its own.
		from := i
		for i+1 < len(data) && (data[i] != 0xff || data[i+1] == 0 || data[i+1] >= 0xd0 && data[i+1] <= 0xd7) {
			i++
		}
		out = append(out, data[from:i]...)
	}
}

// exifOrientation is the orientation (1–8) of an APP1 segment, 1 when it has none.
func exifOrientation(b []byte) int {
	if len(b) < 14 || string(b[:6]) != "Exif\x00\x00" {
		return 1
	}
	b = b[6:]
	var order binary.ByteOrder = binary.BigEndian
	if b[0] == 'I' {
		order = binary.LittleEndian
	}
	at := uint64(order.Uint32(b[4:]))
	if at+2 > uint64(len(b)) {
		return 1
	}
	entries := b[at+2:]
	for range order.Uint16(b[at:]) {
		if len(entries) < 12 {
			return 1
		}
		if order.Uint16(entries) == 0x0112 {
			if o := int(order.Uint16(entries[8:])); o >= 1 && o <= 8 {
				return o
			}
			return 1
		}
		entries = entries[12:]
	}
	return 1
}

// turned is img as an EXIF orientation of o shows it.
func turned(img image.Image, o int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	size := image.Rect(0, 0, w, h)
	if o >= 5 {
		size = image.Rect(0, 0, h, w)
	}
	out := image.NewRGBA(size)
	for y := range h {
		for x := range w {
			tx, ty := x, y
			switch o {
			case 2:
				tx = w - 1 - x
			case 3:
				tx, ty = w-1-x, h-1-y
			case 4:
				ty = h - 1 - y
			case 5:
				tx, ty = y, x
			case 6:
				tx, ty = h-1-y, x
			case 7:
				tx, ty = h-1-y, w-1-x
			case 8:
				tx, ty = y, w-1-x
			}
			out.Set(tx, ty, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

// cleanGIF keeps the frames, their timing and the loop count, and drops
// comments, text and every other application's data.
func cleanGIF(data []byte) []byte {
	at := 13 // signature and screen descriptor
	if len(data) < at {
		return nil
	}
	table := func(flags byte) int {
		if flags&0x80 == 0 {
			return 0
		}
		return 3 << (flags&7 + 1)
	}
	at += table(data[10])
	if at > len(data) {
		return nil
	}
	out := append(make([]byte, 0, len(data)), data[:at]...)
	// blocks is the index after the sub-blocks that start at i, -1 when they are cut.
	blocks := func(i int) int {
		for i < len(data) {
			n := int(data[i])
			i += n + 1
			if n == 0 {
				return i
			}
		}
		return -1
	}
	for at < len(data) {
		from := at
		switch data[at] {
		case 0x3b:
			return append(out, 0x3b)
		case 0x2c: // a frame
			if at+10 > len(data) {
				return nil
			}
			if at = blocks(at + 11 + table(data[at+9])); at < 0 {
				return nil
			}
			out = append(out, data[from:at]...)
		case 0x21: // an extension
			if at+2 > len(data) {
				return nil
			}
			label := data[at+1]
			if at = blocks(at + 2); at < 0 {
				return nil
			}
			ext := data[from:at]
			loop := label == 0xff && len(ext) == 19 && string(ext[3:14]) == "NETSCAPE2.0"
			if label == 0xf9 || loop {
				out = append(out, ext...)
			}
		default:
			return nil
		}
	}
	return nil
}

// webpKept are the chunks that make the picture.
var webpKept = map[string]bool{"VP8X": true, "VP8 ": true, "VP8L": true, "ALPH": true, "ANIM": true, "ANMF": true}

func cleanWebP(data []byte) (out []byte, w, h int) {
	size := uint64(binary.LittleEndian.Uint32(data[4:])) + 8
	if size < 12 || size > uint64(len(data)) {
		return nil, 0, 0
	}
	out = append(make([]byte, 0, len(data)), data[:12]...)
	pixels := false
	for rest := data[12:size]; len(rest) >= 8; { // what follows size is not the picture
		kind, n := string(rest[:4]), uint64(binary.LittleEndian.Uint32(rest[4:]))
		if 8+n > uint64(len(rest)) {
			return nil, 0, 0
		}
		body := rest[8 : 8+n]
		if webpKept[kind] {
			at := len(out)
			out = append(append(out, rest[:8]...), body...)
			if n%2 == 1 {
				out = append(out, 0)
			}
			var cw, ch int
			switch {
			case kind == "VP8X" && n >= 10:
				out[at+8] &^= 0x20 | 0x08 | 0x04 // no color profile, EXIF or XMP any more
				cw = 1 + (int(body[4]) | int(body[5])<<8 | int(body[6])<<16)
				ch = 1 + (int(body[7]) | int(body[8])<<8 | int(body[9])<<16)
			case kind == "VP8L" && n >= 5 && body[0] == 0x2f:
				bits := binary.LittleEndian.Uint32(body[1:])
				cw, ch, pixels = int(bits&0x3fff)+1, int(bits>>14&0x3fff)+1, true
			case kind == "VP8 " && n >= 10 && string(body[3:6]) == "\x9d\x01\x2a":
				cw, ch, pixels = int(binary.LittleEndian.Uint16(body[6:])&0x3fff), int(binary.LittleEndian.Uint16(body[8:])&0x3fff), true
			case kind == "ANMF":
				pixels = true
			}
			if w == 0 {
				w, h = cw, ch // the first chunk says the canvas
			}
		}
		rest = rest[min(8+n+n%2, uint64(len(rest))):]
	}
	if !pixels {
		return nil, 0, 0
	}
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	return out, w, h
}
