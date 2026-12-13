package theme

import (
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"
)

// ParseHex parses a hex colour in the forms settings.ValidColor accepts:
// #rgb, #rgba, #rrggbb and #rrggbbaa (case-insensitive). The short forms
// repeat each digit, as CSS does. The result is non-premultiplied, which is
// what Gio's paint.ColorOp takes.
func ParseHex(s string) (color.NRGBA, error) {
	if len(s) == 0 || s[0] != '#' {
		return color.NRGBA{}, fmt.Errorf("theme: colour %q must start with #", s)
	}
	h := s[1:]
	for i := 0; i < len(h); i++ {
		if !isHex(h[i]) {
			return color.NRGBA{}, fmt.Errorf("theme: colour %q has a non-hex digit", s)
		}
	}
	var d [8]uint8 // digits of #rrggbbaa
	switch len(h) {
	case 3, 4:
		for i := 0; i < len(h); i++ {
			d[2*i], d[2*i+1] = hexVal(h[i]), hexVal(h[i])
		}
		if len(h) == 3 {
			d[6], d[7] = 0xf, 0xf
		}
	case 6, 8:
		for i := 0; i < len(h); i++ {
			d[i] = hexVal(h[i])
		}
		if len(h) == 6 {
			d[6], d[7] = 0xf, 0xf
		}
	default:
		return color.NRGBA{}, fmt.Errorf("theme: colour %q must have 3, 4, 6 or 8 hex digits", s)
	}
	return color.NRGBA{R: d[0]<<4 | d[1], G: d[2]<<4 | d[3], B: d[4]<<4 | d[5], A: d[6]<<4 | d[7]}, nil
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func hexVal(c byte) uint8 {
	switch {
	case c >= 'a':
		return c - 'a' + 10
	case c >= 'A':
		return c - 'A' + 10
	}
	return c - '0'
}

// parseCSS parses the two literal forms style.css uses for colours: a hex
// colour or rgba(r, g, b, a) with literal numbers (a in 0..1, rounded to the
// nearest 1/255 as browsers do). Anything else is an error.
func parseCSS(s string) (color.NRGBA, error) {
	if strings.HasPrefix(s, "#") {
		return ParseHex(s)
	}
	inner, ok := strings.CutPrefix(s, "rgba(")
	if !ok {
		return color.NRGBA{}, fmt.Errorf("theme: unsupported CSS colour %q", s)
	}
	inner, ok = strings.CutSuffix(inner, ")")
	parts := strings.Split(inner, ",")
	if !ok || len(parts) != 4 {
		return color.NRGBA{}, fmt.Errorf("theme: unsupported CSS colour %q", s)
	}
	var ch [3]uint8
	for i := 0; i < 3; i++ {
		v, err := strconv.Atoi(strings.TrimSpace(parts[i]))
		if err != nil || v < 0 || v > 255 {
			return color.NRGBA{}, fmt.Errorf("theme: bad channel in %q", s)
		}
		ch[i] = uint8(v)
	}
	a, err := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
	if err != nil || a < 0 || a > 1 {
		return color.NRGBA{}, fmt.Errorf("theme: bad alpha in %q", s)
	}
	return color.NRGBA{R: ch[0], G: ch[1], B: ch[2], A: uint8(math.Round(a * 255))}, nil
}
