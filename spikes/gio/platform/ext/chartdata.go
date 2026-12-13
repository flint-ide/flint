package ext

import (
	"math"
	"sort"
	"strconv"
	"time"
)

type pt struct {
	x float64 // number, unix seconds, or category index
	y float64
}

type chartData struct {
	v      View
	series [][]pt
	cats   []string  // category labels (x.type category)
	xs     []float64 // distinct x values in order
	xlabel func(float64) string
	cut    bool
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	}
	return 0, false
}

func prepare(v View) *chartData {
	d := &chartData{v: v}
	if len(v.Series) > 10 {
		v.Series = v.Series[:10]
		d.v.Series = v.Series
		d.cut = true
	}
	catIdx := map[string]int{}
	xt := v.X.Type
	if xt == "" {
		xt = "category"
	}
	seen := map[float64]bool{}
	for _, s := range v.Series {
		var pts []pt
		for i, p := range s.Points {
			if i >= 2000 {
				d.cut = true
				break
			}
			if len(p) != 2 {
				continue
			}
			y, ok := toFloat(p[1])
			if !ok {
				continue
			}
			var x float64
			switch xt {
			case "number":
				if x, ok = toFloat(p[0]); !ok {
					continue
				}
			case "date":
				t, okd := parseDate(p[0])
				if !okd {
					continue
				}
				x = float64(t.Unix())
			default:
				k, isStr := p[0].(string)
				if !isStr {
					continue
				}
				idx, have := catIdx[k]
				if !have {
					idx = len(d.cats)
					catIdx[k] = idx
					d.cats = append(d.cats, k)
				}
				x = float64(idx)
			}
			pts = append(pts, pt{x, y})
			if !seen[x] {
				seen[x] = true
				d.xs = append(d.xs, x)
			}
		}
		if xt != "category" { // lines and areas are drawn in the order of x
			sort.SliceStable(pts, func(i, j int) bool { return pts[i].x < pts[j].x })
		}
		d.series = append(d.series, pts)
	}
	if xt != "category" {
		sort.Float64s(d.xs)
	}
	if v.Type == "bar" && len(d.xs) > 500 {
		d.xs = d.xs[:500]
		d.cut = true
	}
	d.xlabel = func(x float64) string {
		switch xt {
		case "date":
			return time.Unix(int64(x), 0).UTC().Format("2006-01-02")
		case "number":
			return strconv.FormatFloat(x, 'g', 5, 64)
		}
		if int(x) < len(d.cats) {
			return d.cats[int(x)]
		}
		return ""
	}
	return d
}

func niceTicks(lo, hi float64, n int) []float64 {
	if hi <= lo {
		hi = lo + 1
	}
	raw := (hi - lo) / float64(n)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step := mag
	for _, m := range []float64{1, 2, 5, 10} {
		if m*mag >= raw {
			step = m * mag
			break
		}
	}
	var out []float64
	for t := math.Ceil(lo/step) * step; t <= hi+step*1e-9; t += step {
		out = append(out, t)
	}
	return out
}
