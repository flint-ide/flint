package markdown

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // registers GIF (first frame only)
	_ "image/jpeg"
	"image/png"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/bmp"  // registers BMP
	_ "golang.org/x/image/webp" // registers WebP
)

// MaxImageBytes caps an image file, like internal/preview.MaxImageBytes.
const MaxImageBytes = 25 << 20

// MaxImagePixels caps the decoded size of an image (a small file can claim
// a huge canvas); 64 Mpx is 256 MB of NRGBA.
const MaxImagePixels = 64 << 20

// ErrUnsupported is returned for image formats this package can't draw.
var ErrUnsupported = errors.New("unsupported image format")

// DecodeImage decodes PNG, JPEG, GIF (first frame), WebP, BMP and ICO (PNG
// or 24/32-bit bitmap entries). name only tells ICO and SVG files apart.
// SVG is not supported: Flint's module has no SVG rasteriser (ErrUnsupported).
func DecodeImage(data []byte, name string) (image.Image, error) {
	ext := strings.ToLower(filepath.Ext(name))
	if ext == ".svg" || looksLikeSVG(data) {
		return nil, fmt.Errorf("%w: SVG", ErrUnsupported)
	}
	if ext == ".ico" || (len(data) >= 4 && bytes.Equal(data[:4], []byte{0, 0, 1, 0})) {
		return decodeICO(data)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > MaxImagePixels {
		return nil, fmt.Errorf("image too large: %d×%d", cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

func looksLikeSVG(data []byte) bool {
	head := data
	if len(head) > 512 {
		head = head[:512]
	}
	s := strings.ToLower(string(head))
	return strings.Contains(s, "<svg") || (strings.HasPrefix(strings.TrimSpace(s), "<?xml") && strings.Contains(s, "svg"))
}

// decodeICO decodes the largest entry of an .ico file.
func decodeICO(data []byte) (image.Image, error) {
	if len(data) < 6 {
		return nil, errors.New("ico: short file")
	}
	n := int(binary.LittleEndian.Uint16(data[4:]))
	if n == 0 || len(data) < 6+16*n {
		return nil, errors.New("ico: bad directory")
	}
	best, bestArea := -1, -1
	for i := 0; i < n; i++ {
		e := data[6+16*i:]
		w, h := int(e[0]), int(e[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		if w*h > bestArea {
			best, bestArea = i, w*h
		}
	}
	e := data[6+16*best:]
	size := int(binary.LittleEndian.Uint32(e[8:]))
	off := int(binary.LittleEndian.Uint32(e[12:]))
	if off < 0 || size < 0 || off+size > len(data) {
		return nil, errors.New("ico: entry out of range")
	}
	ent := data[off : off+size]
	if bytes.HasPrefix(ent, []byte("\x89PNG")) {
		return png.Decode(bytes.NewReader(ent))
	}
	return decodeDIB(ent)
}

// decodeDIB reads the bitmap of an ICO entry: a BITMAPINFOHEADER, then
// 32-bit BGRA or 24-bit BGR rows bottom-up, then a 1-bit AND mask.
func decodeDIB(d []byte) (image.Image, error) {
	if len(d) < 40 {
		return nil, errors.New("ico: short bitmap")
	}
	hdr := int(binary.LittleEndian.Uint32(d))
	w := int(int32(binary.LittleEndian.Uint32(d[4:])))
	h := int(int32(binary.LittleEndian.Uint32(d[8:]))) / 2 // XOR and AND masks
	bpp := int(binary.LittleEndian.Uint16(d[14:]))
	comp := binary.LittleEndian.Uint32(d[16:])
	if w <= 0 || h <= 0 || w > 1024 || h > 1024 || comp != 0 || (bpp != 32 && bpp != 24) || hdr < 40 || hdr > len(d) {
		return nil, fmt.Errorf("%w: ICO bitmap (%d bpp)", ErrUnsupported, bpp)
	}
	stride := (w*bpp/8 + 3) &^ 3
	pix := d[hdr:]
	if len(pix) < stride*h {
		return nil, errors.New("ico: short pixels")
	}
	maskStride := ((w + 31) / 32) * 4
	mask := pix[stride*h:]
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	allZeroAlpha := bpp == 32
	if bpp == 32 {
		for y := 0; y < h && allZeroAlpha; y++ {
			for x := 0; x < w; x++ {
				if pix[(h-1-y)*stride+x*4+3] != 0 {
					allZeroAlpha = false
					break
				}
			}
		}
	}
	for y := 0; y < h; y++ {
		row := pix[(h-1-y)*stride:]
		for x := 0; x < w; x++ {
			var c color.NRGBA
			if bpp == 32 {
				c = color.NRGBA{R: row[x*4+2], G: row[x*4+1], B: row[x*4], A: row[x*4+3]}
			} else {
				c = color.NRGBA{R: row[x*3+2], G: row[x*3+1], B: row[x*3], A: 255}
			}
			if (bpp == 24 || allZeroAlpha) && len(mask) >= maskStride*h {
				if mask[(h-1-y)*maskStride+x/8]&(0x80>>(x%8)) != 0 {
					c.A = 0
				} else {
					c.A = 255
				}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img, nil
}
