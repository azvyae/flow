package ui

import (
	"image/color"
	"math"
	"strconv"

	"gioui.org/f32"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// segment is one absolute path step: M, L, C or Z.
type segment struct {
	op      byte
	a, b, c f32.Point
}

// parsePath reads SVG path data. It covers the whole grammar, with curves
// and arcs turned into cubic Béziers. Bad data ends the path early.
func parsePath(d string) []segment {
	var out []segment
	i := 0
	skip := func() {
		for i < len(d) && (d[i] == ' ' || d[i] == ',' || d[i] == '\n' || d[i] == '\t') {
			i++
		}
	}
	bad := false
	num := func() float32 {
		skip()
		start, dot, exp := i, false, false
		for ; i < len(d); i++ {
			c := d[i]
			switch {
			case c >= '0' && c <= '9':
			case (c == '-' || c == '+') && (i == start || d[i-1] == 'e' || d[i-1] == 'E'):
			case c == '.' && !dot && !exp:
				dot = true
			case (c == 'e' || c == 'E') && !exp:
				exp = true
			default:
				goto done
			}
		}
	done:
		v, err := strconv.ParseFloat(d[start:i], 32)
		bad = bad || err != nil
		return float32(v)
	}
	flag := func() bool { // arc flags may be written without separators
		skip()
		if i >= len(d) {
			bad = true
			return false
		}
		i++
		return d[i-1] == '1'
	}
	var cmd byte
	var pos, start, ctrl f32.Point
	for {
		skip()
		if i >= len(d) || bad {
			return out
		}
		if c := d[i]; (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
			cmd = c
			i++
		} else if cmd == 'M' {
			cmd = 'L'
		} else if cmd == 'm' {
			cmd = 'l'
		}
		rel := cmd >= 'a'
		var base f32.Point
		if rel {
			base = pos
		}
		pt := func() f32.Point { x := num(); y := num(); return base.Add(f32.Pt(x, y)) }
		line := func(p f32.Point) { out = append(out, segment{op: 'L', a: p}); pos, ctrl = p, p }
		cubic := func(a, b, p f32.Point) {
			out = append(out, segment{op: 'C', a: a, b: b, c: p})
			pos, ctrl = p, b
		}
		switch cmd {
		case 'M', 'm':
			pos = pt()
			start, ctrl = pos, pos
			out = append(out, segment{op: 'M', a: pos})
		case 'L', 'l':
			line(pt())
		case 'H', 'h':
			line(f32.Pt(base.X+num(), pos.Y))
		case 'V', 'v':
			line(f32.Pt(pos.X, base.Y+num()))
		case 'C', 'c':
			a := pt()
			b := pt()
			cubic(a, b, pt())
		case 'S', 's':
			a := pos.Mul(2).Sub(ctrl)
			b := pt()
			cubic(a, b, pt())
		case 'Q', 'q':
			q := pt()
			p := pt()
			cubic(pos.Add(q.Sub(pos).Mul(2.0/3)), p.Add(q.Sub(p).Mul(2.0/3)), p)
		case 'A', 'a':
			rx, ry, rot := num(), num(), num()
			large, sweep := flag(), flag()
			for _, c := range arc(pos, rx, ry, rot, large, sweep, pt()) {
				cubic(c[0], c[1], c[2])
			}
			ctrl = pos
		case 'Z', 'z':
			out = append(out, segment{op: 'Z'})
			pos, ctrl = start, start
		default:
			return out
		}
	}
}

// arc converts an SVG elliptical arc to cubics (SVG 1.1, appendix F.6).
func arc(p0 f32.Point, rxf, ryf, rot float32, large, sweep bool, p1 f32.Point) [][3]f32.Point {
	rx, ry := math.Abs(float64(rxf)), math.Abs(float64(ryf))
	if p0 == p1 {
		return nil
	}
	if rx == 0 || ry == 0 {
		return [][3]f32.Point{{p0, p1, p1}}
	}
	sin, cos := math.Sincos(float64(rot) * math.Pi / 180)
	dx, dy := float64(p0.X-p1.X)/2, float64(p0.Y-p1.Y)/2
	x, y := cos*dx+sin*dy, -sin*dx+cos*dy
	if l := x*x/(rx*rx) + y*y/(ry*ry); l > 1 {
		rx, ry = rx*math.Sqrt(l), ry*math.Sqrt(l)
	}
	k := math.Sqrt(math.Max(0, (rx*rx*ry*ry-rx*rx*y*y-ry*ry*x*x)/(rx*rx*y*y+ry*ry*x*x)))
	if large == sweep {
		k = -k
	}
	cx, cy := k*rx*y/ry, -k*ry*x/rx
	ox := cos*cx - sin*cy + float64(p0.X+p1.X)/2
	oy := sin*cx + cos*cy + float64(p0.Y+p1.Y)/2
	t0 := math.Atan2((y-cy)/ry, (x-cx)/rx)
	delta := math.Atan2((-y-cy)/ry, (-x-cx)/rx) - t0
	if sweep && delta < 0 {
		delta += 2 * math.Pi
	} else if !sweep && delta > 0 {
		delta -= 2 * math.Pi
	}
	n := int(math.Ceil(math.Abs(delta)/(math.Pi/2) - 1e-6))
	step := delta / float64(n)
	h := 4.0 / 3 * math.Tan(step/4)
	at := func(ux, uy float64) f32.Point {
		ux, uy = ux*rx, uy*ry
		return f32.Pt(float32(cos*ux-sin*uy+ox), float32(sin*ux+cos*uy+oy))
	}
	out := make([][3]f32.Point, n)
	for i := range out {
		s0, c0 := math.Sincos(t0 + float64(i)*step)
		s1, c1 := math.Sincos(t0 + float64(i+1)*step)
		out[i] = [3]f32.Point{at(c0-h*s0, s0+h*c0), at(c1+h*s1, s1-h*c1), at(c1, s1)}
	}
	out[n-1][2] = p1
	return out
}

var parsedIcons = map[string][]segment{} // used on the window goroutine only

// drawIcon fills an icon in a square of size pixels at the current offset.
func drawIcon(ops *op.Ops, name string, size int, c color.NRGBA) {
	segs, ok := parsedIcons[name]
	if !ok {
		segs = parsePath(iconPaths[name])
		parsedIcons[name] = segs
	}
	fillPath(ops, segs, float32(size)/256, c)
}

func fillPath(ops *op.Ops, segs []segment, k float32, c color.NRGBA) {
	if len(segs) == 0 {
		return
	}
	var p clip.Path
	p.Begin(ops)
	for _, s := range segs {
		switch s.op {
		case 'M':
			p.MoveTo(s.a.Mul(k))
		case 'L':
			p.LineTo(s.a.Mul(k))
		case 'C':
			p.CubeTo(s.a.Mul(k), s.b.Mul(k), s.c.Mul(k))
		case 'Z':
			p.Close()
		}
	}
	paint.FillShape(ops, c, clip.Outline{Path: p.End()}.Op())
}
