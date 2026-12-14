package icons

import (
	"fmt"
	"math"
	"strconv"

	"gioui.org/f32"
)

// Op is the kind of a path Segment.
type Op uint8

// The segment kinds. Every coordinate is absolute and every arc has been
// turned into cubic curves, so a consumer needs no SVG knowledge.
const (
	// MoveTo starts a sub-path at P[0].
	MoveTo Op = iota
	// LineTo draws a line to P[0].
	LineTo
	// QuadTo draws a quadratic curve with control point P[0] to P[1].
	QuadTo
	// CubeTo draws a cubic curve with control points P[0] and P[1] to P[2].
	CubeTo
	// Close closes the sub-path.
	Close
)

// Segment is one drawing command of a path.
type Segment struct {
	Op Op
	P  [3]f32.Point
}

// ParsePath parses SVG path data (the "d" attribute: M L H V C S Q T A Z, in
// upper and lower case, with implicit repeats and the compact number syntax
// of minified SVG such as "a2 2 0 0 1-2-2" or ".5.5") into absolute Segments.
// Elliptical arcs become cubic curves (SVG 1.1, appendix F.6).
func ParsePath(d string) ([]Segment, error) {
	sc := scanner{s: d}
	var out []Segment
	var cur, start, lastCubic, lastQuad f32.Point
	var prev byte // the previous command letter, upper case
	needMove := false
	argc := map[byte]int{'M': 2, 'L': 2, 'H': 1, 'V': 1, 'C': 6, 'S': 4, 'Q': 4, 'T': 2, 'A': 7, 'Z': 0}
	var cmd byte
	for {
		sc.skip()
		if sc.done() {
			return out, nil
		}
		if c := sc.peek(); isLetter(c) {
			cmd = c
			sc.i++
		} else if cmd == 0 || cmd == 'Z' || cmd == 'z' {
			return nil, fmt.Errorf("icons: path %q: number at %d with no command", d, sc.i)
		}
		up := upper(cmd)
		n, ok := argc[up]
		if !ok {
			return nil, fmt.Errorf("icons: path %q: unknown command %q", d, cmd)
		}
		rel := cmd >= 'a'
		if up == 'Z' {
			out = append(out, Segment{Op: Close})
			cur, needMove = start, true
			prev = 'Z'
			continue
		}
		var a [7]float64
		for k := 0; k < n; k++ {
			var v float64
			var ok bool
			if up == 'A' && (k == 3 || k == 4) {
				v, ok = sc.flag()
			} else {
				v, ok = sc.number()
			}
			if !ok {
				return nil, fmt.Errorf("icons: path %q: command %q needs %d numbers (at %d)", d, cmd, n, sc.i)
			}
			a[k] = v
		}
		pt := func(x, y float64) f32.Point {
			if rel {
				return f32.Pt(cur.X+float32(x), cur.Y+float32(y))
			}
			return f32.Pt(float32(x), float32(y))
		}
		if needMove && up != 'M' {
			out = append(out, Segment{Op: MoveTo, P: [3]f32.Point{start}})
		}
		needMove = false
		switch up {
		case 'M':
			p := pt(a[0], a[1])
			out = append(out, Segment{Op: MoveTo, P: [3]f32.Point{p}})
			cur, start = p, p
			// Further pairs after a MoveTo are LineTos.
			if cmd == 'M' {
				cmd = 'L'
			} else {
				cmd = 'l'
			}
		case 'L':
			p := pt(a[0], a[1])
			out = append(out, Segment{Op: LineTo, P: [3]f32.Point{p}})
			cur = p
		case 'H':
			p := cur
			if rel {
				p.X += float32(a[0])
			} else {
				p.X = float32(a[0])
			}
			out = append(out, Segment{Op: LineTo, P: [3]f32.Point{p}})
			cur = p
		case 'V':
			p := cur
			if rel {
				p.Y += float32(a[0])
			} else {
				p.Y = float32(a[0])
			}
			out = append(out, Segment{Op: LineTo, P: [3]f32.Point{p}})
			cur = p
		case 'C', 'S':
			var c1 f32.Point
			k := 0
			if up == 'C' {
				c1 = pt(a[0], a[1])
				k = 2
			} else {
				c1 = cur
				if prev == 'C' || prev == 'S' {
					c1 = cur.Mul(2).Sub(lastCubic)
				}
			}
			c2, p := pt(a[k], a[k+1]), pt(a[k+2], a[k+3])
			out = append(out, Segment{Op: CubeTo, P: [3]f32.Point{c1, c2, p}})
			lastCubic, cur = c2, p
		case 'Q', 'T':
			var c f32.Point
			k := 0
			if up == 'Q' {
				c = pt(a[0], a[1])
				k = 2
			} else {
				c = cur
				if prev == 'Q' || prev == 'T' {
					c = cur.Mul(2).Sub(lastQuad)
				}
			}
			p := pt(a[k], a[k+1])
			out = append(out, Segment{Op: QuadTo, P: [3]f32.Point{c, p}})
			lastQuad, cur = c, p
		case 'A':
			p := pt(a[5], a[6])
			out = append(out, arcToCubics(cur, p, a[0], a[1], a[2], a[3] != 0, a[4] != 0)...)
			cur = p
		}
		prev = up
	}
}

func upper(c byte) byte {
	if c >= 'a' {
		return c - 32
	}
	return c
}

func isLetter(c byte) bool { return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' }

// scanner reads the tokens of path data.
type scanner struct {
	s string
	i int
}

func (sc *scanner) done() bool { return sc.i >= len(sc.s) }
func (sc *scanner) peek() byte { return sc.s[sc.i] }

// skip passes white space and commas.
func (sc *scanner) skip() {
	for sc.i < len(sc.s) {
		switch sc.s[sc.i] {
		case ' ', '\t', '\n', '\r', ',':
			sc.i++
		default:
			return
		}
	}
}

// number reads [+-]digits[.digits][e[+-]digits], also ".5" and "5.".
// "1.5.5" is 1.5 and .5: a second '.' ends the number.
func (sc *scanner) number() (float64, bool) {
	sc.skip()
	start := sc.i
	i := start
	if i < len(sc.s) && (sc.s[i] == '+' || sc.s[i] == '-') {
		i++
	}
	digits := 0
	for i < len(sc.s) && sc.s[i] >= '0' && sc.s[i] <= '9' {
		i++
		digits++
	}
	if i < len(sc.s) && sc.s[i] == '.' {
		i++
		for i < len(sc.s) && sc.s[i] >= '0' && sc.s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0, false
	}
	if i < len(sc.s) && (sc.s[i] == 'e' || sc.s[i] == 'E') {
		j := i + 1
		if j < len(sc.s) && (sc.s[j] == '+' || sc.s[j] == '-') {
			j++
		}
		if j < len(sc.s) && sc.s[j] >= '0' && sc.s[j] <= '9' {
			for j < len(sc.s) && sc.s[j] >= '0' && sc.s[j] <= '9' {
				j++
			}
			i = j
		}
	}
	v, err := strconv.ParseFloat(sc.s[start:i], 64)
	if err != nil {
		return 0, false
	}
	sc.i = i
	return v, true
}

// flag reads an arc flag: one character, 0 or 1 (which may touch the next number).
func (sc *scanner) flag() (float64, bool) {
	sc.skip()
	if sc.i < len(sc.s) && (sc.s[sc.i] == '0' || sc.s[sc.i] == '1') {
		v := float64(sc.s[sc.i] - '0')
		sc.i++
		return v, true
	}
	return 0, false
}

// arcToCubics converts an SVG elliptical arc from p0 to p1 into cubic curves,
// at most a quarter turn each (SVG 1.1, F.6.5 and F.6.6).
func arcToCubics(p0, p1 f32.Point, rx, ry, phiDeg float64, large, sweep bool) []Segment {
	if p0 == p1 {
		return nil
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		return []Segment{{Op: LineTo, P: [3]f32.Point{p1}}}
	}
	phi := phiDeg * math.Pi / 180
	sinP, cosP := math.Sincos(phi)
	x1, y1 := float64(p0.X), float64(p0.Y)
	x2, y2 := float64(p1.X), float64(p1.Y)
	dx, dy := (x1-x2)/2, (y1-y2)/2
	x1p := cosP*dx + sinP*dy
	y1p := -sinP*dx + cosP*dy
	// Scale the radii up when they are too small to reach the end point.
	if l := x1p*x1p/(rx*rx) + y1p*y1p/(ry*ry); l > 1 {
		s := math.Sqrt(l)
		rx, ry = rx*s, ry*s
	}
	num := rx*rx*ry*ry - rx*rx*y1p*y1p - ry*ry*x1p*x1p
	den := rx*rx*y1p*y1p + ry*ry*x1p*x1p
	co := 0.0
	if den != 0 && num > 0 {
		co = math.Sqrt(num / den)
	}
	if large == sweep {
		co = -co
	}
	cxp := co * rx * y1p / ry
	cyp := -co * ry * x1p / rx
	cx := cosP*cxp - sinP*cyp + (x1+x2)/2
	cy := sinP*cxp + cosP*cyp + (y1+y2)/2
	ang := func(ux, uy, vx, vy float64) float64 {
		return math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy)
	}
	th1 := ang(1, 0, (x1p-cxp)/rx, (y1p-cyp)/ry)
	dth := ang((x1p-cxp)/rx, (y1p-cyp)/ry, (-x1p-cxp)/rx, (-y1p-cyp)/ry)
	if !sweep && dth > 0 {
		dth -= 2 * math.Pi
	} else if sweep && dth < 0 {
		dth += 2 * math.Pi
	}
	n := int(math.Ceil(math.Abs(dth)/(math.Pi/2) - 1e-9))
	if n < 1 {
		n = 1
	}
	step := dth / float64(n)
	k := 4.0 / 3.0 * math.Tan(step/4)
	pointAt := func(t float64) (x, y, dxdt, dydt float64) {
		s, c := math.Sincos(t)
		x = cx + rx*c*cosP - ry*s*sinP
		y = cy + rx*c*sinP + ry*s*cosP
		dxdt = -rx*s*cosP - ry*c*sinP
		dydt = -rx*s*sinP + ry*c*cosP
		return
	}
	out := make([]Segment, 0, n)
	t := th1
	for i := 0; i < n; i++ {
		ax, ay, adx, ady := pointAt(t)
		bx, by, bdx, bdy := pointAt(t + step)
		end := f32.Pt(float32(bx), float32(by))
		if i == n-1 {
			end = p1 // no drift at the end point
		}
		out = append(out, Segment{Op: CubeTo, P: [3]f32.Point{
			f32.Pt(float32(ax+k*adx), float32(ay+k*ady)),
			f32.Pt(float32(bx-k*bdx), float32(by-k*bdy)),
			end,
		}})
		t += step
	}
	return out
}
