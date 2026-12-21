package categoryicons

import (
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// The icon sources are plain line-icon SVGs on a 24x24 grid. Only the subset
// such icons need is understood; anything else is an error, so an edit that
// would silently render differently in the clients fails the tests instead:
//
//   - <svg viewBox="0 0 W H"> holding <g>, <path>, <circle>, <ellipse>,
//     <rect> (rx/ry), <line>, <polyline>, <polygon>;
//   - presentation attributes fill, stroke ("none" or any colour: the icon is
//     single-colour, the client tints it), stroke-width, stroke-linecap,
//     stroke-linejoin, inherited from the <svg> and <g> ancestors;
//   - transform on <g> or a shape: translate, rotate, scale (uniform), matrix
//     without shear;
//   - every path command (M L H V C S Q T A Z, absolute and relative).

type point struct{ X, Y float64 }

func (p point) add(q point) point      { return point{p.X + q.X, p.Y + q.Y} }
func (p point) sub(q point) point      { return point{p.X - q.X, p.Y - q.Y} }
func (p point) mul(k float64) point    { return point{p.X * k, p.Y * k} }
func (p point) near(q point) bool      { return math.Abs(p.X-q.X) < 1e-6 && math.Abs(p.Y-q.Y) < 1e-6 }
func lerp(p, q point, t float64) point { return p.add(q.sub(p).mul(t)) }
func (m affine) apply(p point) point   { return point{m.a*p.X + m.c*p.Y + m.e, m.b*p.X + m.d*p.Y + m.f} }
func identity() affine                 { return affine{a: 1, d: 1} }
func (m affine) scaleFactor() float64  { return math.Sqrt(math.Abs(m.a*m.d - m.b*m.c)) }
func (m affine) isConformal() bool     { return math.Abs(m.a-m.d) < 1e-9 && math.Abs(m.b+m.c) < 1e-9 }
func (m affine) mulAffine(n affine) affine {
	// m * n (apply n first, then m).
	return affine{
		a: m.a*n.a + m.c*n.b,
		b: m.b*n.a + m.d*n.b,
		c: m.a*n.c + m.c*n.d,
		d: m.b*n.c + m.d*n.d,
		e: m.a*n.e + m.c*n.f + m.e,
		f: m.b*n.e + m.d*n.f + m.f,
	}
}

// affine is the SVG matrix(a b c d e f).
type affine struct{ a, b, c, d, e, f float64 }

// node is one bezier vertex with absolute in/out control points.
type node struct{ V, In, Out point }

// subpath is a run of cubic segments between consecutive nodes.
type subpath struct {
	Nodes  []node
	Closed bool
}

// paint is the resolved style of one drawable element.
type paint struct {
	Fill        bool
	Stroke      bool
	StrokeWidth float64
	LineCap     int // Lottie: 1 butt, 2 round, 3 square
	LineJoin    int // Lottie: 1 miter, 2 round, 3 bevel
}

// element is one drawable SVG element: its geometry (already transformed to
// viewBox space) and paint.
type element struct {
	Name  string
	Paths []subpath
	Paint paint
}

// icon is a parsed SVG source.
type icon struct {
	W, H     float64
	Elements []element
}

type styleState struct {
	fill, stroke string
	strokeWidth  float64
	lineCap      string
	lineJoin     string
	transform    affine
}

func parseSVG(data []byte) (icon, error) {
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	var (
		out     icon
		stack   []styleState
		seenSVG bool
		counter int
	)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return icon{}, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			attrs := map[string]string{}
			for _, a := range t.Attr {
				if a.Name.Space != "" && a.Name.Space != "http://www.w3.org/2000/svg" {
					continue // xmlns:* and friends
				}
				if a.Name.Local == "xmlns" {
					continue
				}
				attrs[a.Name.Local] = strings.TrimSpace(a.Value)
			}
			if !seenSVG {
				if t.Name.Local != "svg" {
					return icon{}, fmt.Errorf("root element is <%s>, want <svg>", t.Name.Local)
				}
				seenSVG = true
				vb := numbers(attrs["viewBox"])
				if len(vb) != 4 || vb[0] != 0 || vb[1] != 0 || vb[2] <= 0 || vb[3] <= 0 {
					return icon{}, fmt.Errorf("svg viewBox %q, want \"0 0 W H\"", attrs["viewBox"])
				}
				out.W, out.H = vb[2], vb[3]
				base := styleState{fill: "black", stroke: "none", strokeWidth: 1, lineCap: "butt", lineJoin: "miter", transform: identity()}
				st, err := applyStyle(base, attrs, "svg", map[string]bool{"viewBox": true, "width": true, "height": true})
				if err != nil {
					return icon{}, err
				}
				stack = append(stack, st)
				continue
			}
			parent := stack[len(stack)-1]
			switch t.Name.Local {
			case "g":
				st, err := applyStyle(parent, attrs, "g", nil)
				if err != nil {
					return icon{}, err
				}
				stack = append(stack, st)
			case "title", "desc":
				if err := dec.Skip(); err != nil {
					return icon{}, err
				}
			default:
				counter++
				el, err := parseShape(t.Name.Local, attrs, parent)
				if err != nil {
					return icon{}, fmt.Errorf("<%s> #%d: %w", t.Name.Local, counter, err)
				}
				el.Name = fmt.Sprintf("%s %d", t.Name.Local, counter)
				out.Elements = append(out.Elements, el)
				stack = append(stack, parent) // its own end tag pops this
			}
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if !seenSVG {
		return icon{}, fmt.Errorf("no <svg> element")
	}
	if len(out.Elements) == 0 {
		return icon{}, fmt.Errorf("svg draws nothing")
	}
	return out, nil
}

var styleAttrs = map[string]bool{
	"fill": true, "stroke": true, "stroke-width": true,
	"stroke-linecap": true, "stroke-linejoin": true, "transform": true,
}

// applyStyle folds an element's presentation attributes into the inherited
// state. Attributes outside styleAttrs and the element's own geometry
// (allowed) are rejected.
func applyStyle(parent styleState, attrs map[string]string, tag string, allowed map[string]bool) (styleState, error) {
	st := parent
	for k, v := range attrs {
		if allowed[k] {
			continue
		}
		if !styleAttrs[k] {
			return st, fmt.Errorf("<%s>: unsupported attribute %q", tag, k)
		}
		switch k {
		case "fill":
			st.fill = v
		case "stroke":
			st.stroke = v
		case "stroke-width":
			w, err := strconv.ParseFloat(v, 64)
			if err != nil || w <= 0 {
				return st, fmt.Errorf("<%s>: bad stroke-width %q", tag, v)
			}
			st.strokeWidth = w
		case "stroke-linecap":
			st.lineCap = v
		case "stroke-linejoin":
			st.lineJoin = v
		case "transform":
			m, err := parseTransform(v)
			if err != nil {
				return st, fmt.Errorf("<%s>: %w", tag, err)
			}
			st.transform = parent.transform.mulAffine(m)
		}
	}
	return st, nil
}

func resolvePaint(st styleState) (paint, error) {
	p := paint{
		Fill:        st.fill != "none",
		Stroke:      st.stroke != "none",
		StrokeWidth: st.strokeWidth * st.transform.scaleFactor(),
	}
	switch st.lineCap {
	case "butt":
		p.LineCap = 1
	case "round":
		p.LineCap = 2
	case "square":
		p.LineCap = 3
	default:
		return p, fmt.Errorf("stroke-linecap %q", st.lineCap)
	}
	switch st.lineJoin {
	case "miter":
		p.LineJoin = 1
	case "round":
		p.LineJoin = 2
	case "bevel":
		p.LineJoin = 3
	default:
		return p, fmt.Errorf("stroke-linejoin %q", st.lineJoin)
	}
	if !p.Fill && !p.Stroke {
		return p, fmt.Errorf("neither filled nor stroked")
	}
	if !st.transform.isConformal() {
		return p, fmt.Errorf("transform must not shear or scale unevenly")
	}
	return p, nil
}

func parseShape(tag string, attrs map[string]string, parent styleState) (element, error) {
	geometry := map[string][]string{
		"path":     {"d"},
		"circle":   {"cx", "cy", "r"},
		"ellipse":  {"cx", "cy", "rx", "ry"},
		"rect":     {"x", "y", "width", "height", "rx", "ry"},
		"line":     {"x1", "y1", "x2", "y2"},
		"polyline": {"points"},
		"polygon":  {"points"},
	}
	names, ok := geometry[tag]
	if !ok {
		return element{}, fmt.Errorf("unsupported element")
	}
	allowed := map[string]bool{}
	for _, n := range names {
		allowed[n] = true
	}
	st, err := applyStyle(parent, attrs, tag, allowed)
	if err != nil {
		return element{}, err
	}
	p, err := resolvePaint(st)
	if err != nil {
		return element{}, err
	}
	num := func(name string) (float64, error) {
		v, ok := attrs[name]
		if !ok {
			return 0, nil
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return 0, fmt.Errorf("bad %s %q", name, v)
		}
		return f, nil
	}
	var nums = map[string]float64{}
	for _, n := range names {
		if n == "d" || n == "points" {
			continue
		}
		f, err := num(n)
		if err != nil {
			return element{}, err
		}
		nums[n] = f
	}
	var paths []subpath
	switch tag {
	case "path":
		paths, err = parsePathData(attrs["d"])
		if err != nil {
			return element{}, err
		}
	case "circle":
		if nums["r"] <= 0 {
			return element{}, fmt.Errorf("r must be positive")
		}
		paths = []subpath{ellipsePath(nums["cx"], nums["cy"], nums["r"], nums["r"])}
	case "ellipse":
		if nums["rx"] <= 0 || nums["ry"] <= 0 {
			return element{}, fmt.Errorf("rx/ry must be positive")
		}
		paths = []subpath{ellipsePath(nums["cx"], nums["cy"], nums["rx"], nums["ry"])}
	case "rect":
		rx, ry := nums["rx"], nums["ry"]
		if _, ok := attrs["ry"]; !ok {
			ry = rx
		}
		if _, ok := attrs["rx"]; !ok {
			rx = ry
		}
		if nums["width"] <= 0 || nums["height"] <= 0 {
			return element{}, fmt.Errorf("width/height must be positive")
		}
		paths = []subpath{rectPath(nums["x"], nums["y"], nums["width"], nums["height"], rx, ry)}
	case "line":
		b := newBuilder()
		b.moveTo(point{nums["x1"], nums["y1"]})
		b.lineTo(point{nums["x2"], nums["y2"]})
		paths = b.finish()
	case "polyline", "polygon":
		pts := numbers(attrs["points"])
		if len(pts) < 4 || len(pts)%2 != 0 {
			return element{}, fmt.Errorf("bad points")
		}
		b := newBuilder()
		b.moveTo(point{pts[0], pts[1]})
		for i := 2; i < len(pts); i += 2 {
			b.lineTo(point{pts[i], pts[i+1]})
		}
		if tag == "polygon" {
			b.close()
		}
		paths = b.finish()
	}
	for i := range paths {
		for j := range paths[i].Nodes {
			n := &paths[i].Nodes[j]
			n.V, n.In, n.Out = st.transform.apply(n.V), st.transform.apply(n.In), st.transform.apply(n.Out)
		}
	}
	return element{Paths: paths, Paint: p}, nil
}

// ---- path building ----

type builder struct {
	paths []subpath
	cur   *subpath
}

func newBuilder() *builder { return &builder{} }

func (b *builder) moveTo(p point) {
	b.flush()
	b.cur = &subpath{Nodes: []node{{V: p, In: p, Out: p}}}
}

func (b *builder) last() *node { return &b.cur.Nodes[len(b.cur.Nodes)-1] }

func (b *builder) lineTo(p point) {
	b.cur.Nodes = append(b.cur.Nodes, node{V: p, In: p, Out: p})
}

func (b *builder) cubicTo(c1, c2, p point) {
	b.last().Out = c1
	b.cur.Nodes = append(b.cur.Nodes, node{V: p, In: c2, Out: p})
}

func (b *builder) close() {
	if b.cur == nil {
		return
	}
	b.cur.Closed = true
	if n := len(b.cur.Nodes); n > 1 && b.cur.Nodes[n-1].V.near(b.cur.Nodes[0].V) {
		// The explicit closing vertex coincides with the start: fold it in
		// so the closing segment is not a zero-length one.
		b.cur.Nodes[0].In = b.cur.Nodes[n-1].In
		b.cur.Nodes = b.cur.Nodes[:n-1]
	}
	b.flush()
}

func (b *builder) flush() {
	if b.cur != nil && (len(b.cur.Nodes) > 1 || b.cur.Closed) {
		b.paths = append(b.paths, *b.cur)
	}
	b.cur = nil
}

func (b *builder) finish() []subpath {
	b.flush()
	return b.paths
}

// ---- shapes as beziers ----

// kappa is the control distance of a cubic quarter circle.
const kappa = 0.5522847498307936

func ellipsePath(cx, cy, rx, ry float64) subpath {
	kx, ky := rx*kappa, ry*kappa
	// Clockwise (y down) from the top, as an export would draw it.
	top := point{cx, cy - ry}
	right := point{cx + rx, cy}
	bottom := point{cx, cy + ry}
	left := point{cx - rx, cy}
	return subpath{Closed: true, Nodes: []node{
		{V: top, In: point{cx - kx, cy - ry}, Out: point{cx + kx, cy - ry}},
		{V: right, In: point{cx + rx, cy - ky}, Out: point{cx + rx, cy + ky}},
		{V: bottom, In: point{cx + kx, cy + ry}, Out: point{cx - kx, cy + ry}},
		{V: left, In: point{cx - rx, cy + ky}, Out: point{cx - rx, cy - ky}},
	}}
}

func rectPath(x, y, w, h, rx, ry float64) subpath {
	rx = math.Min(math.Max(rx, 0), w/2)
	ry = math.Min(math.Max(ry, 0), h/2)
	b := newBuilder()
	if rx == 0 || ry == 0 {
		b.moveTo(point{x, y})
		b.lineTo(point{x + w, y})
		b.lineTo(point{x + w, y + h})
		b.lineTo(point{x, y + h})
		b.close()
		return b.finish()[0]
	}
	kx, ky := rx*kappa, ry*kappa
	b.moveTo(point{x + rx, y})
	b.lineTo(point{x + w - rx, y})
	b.cubicTo(point{x + w - rx + kx, y}, point{x + w, y + ry - ky}, point{x + w, y + ry})
	b.lineTo(point{x + w, y + h - ry})
	b.cubicTo(point{x + w, y + h - ry + ky}, point{x + w - rx + kx, y + h}, point{x + w - rx, y + h})
	b.lineTo(point{x + rx, y + h})
	b.cubicTo(point{x + rx - kx, y + h}, point{x, y + h - ry + ky}, point{x, y + h - ry})
	b.lineTo(point{x, y + ry})
	b.cubicTo(point{x, y + ry - ky}, point{x + rx - kx, y}, point{x + rx, y})
	b.close()
	return b.finish()[0]
}

// ---- path data ----

func parsePathData(d string) ([]subpath, error) {
	toks, err := tokenizePath(d)
	if err != nil {
		return nil, err
	}
	b := newBuilder()
	var (
		cur, start  point
		lastCtrl    point
		lastCmd     byte
		i           int
		haveCurrent bool
	)
	next := func() (float64, error) {
		if i >= len(toks) || toks[i].cmd != 0 {
			return 0, fmt.Errorf("path %q: missing number", d)
		}
		v := toks[i].num
		i++
		return v, nil
	}
	nextPoint := func(rel bool) (point, error) {
		x, err := next()
		if err != nil {
			return point{}, err
		}
		y, err := next()
		if err != nil {
			return point{}, err
		}
		if rel {
			return point{cur.X + x, cur.Y + y}, nil
		}
		return point{x, y}, nil
	}
	hasNumber := func() bool { return i < len(toks) && toks[i].cmd == 0 }
	for i < len(toks) {
		if toks[i].cmd == 0 {
			return nil, fmt.Errorf("path %q: number without a command", d)
		}
		cmd := toks[i].cmd
		i++
		rel := cmd >= 'a'
		upper := cmd &^ 0x20
		if upper != 'M' && !haveCurrent {
			return nil, fmt.Errorf("path %q: must start with M", d)
		}
		first := true
		for first || hasNumber() {
			first = false
			switch upper {
			case 'M':
				p, err := nextPoint(rel)
				if err != nil {
					return nil, err
				}
				b.moveTo(p)
				cur, start, haveCurrent = p, p, true
				// Extra pairs after M are implicit L.
				for hasNumber() {
					q, err := nextPoint(rel)
					if err != nil {
						return nil, err
					}
					b.lineTo(q)
					cur = q
				}
				lastCtrl = cur
			case 'L':
				p, err := nextPoint(rel)
				if err != nil {
					return nil, err
				}
				b.ensureStarted(cur)
				b.lineTo(p)
				cur, lastCtrl = p, p
			case 'H', 'V':
				v, err := next()
				if err != nil {
					return nil, err
				}
				p := cur
				if upper == 'H' {
					p.X = v
					if rel {
						p.X = cur.X + v
					}
				} else {
					p.Y = v
					if rel {
						p.Y = cur.Y + v
					}
				}
				b.ensureStarted(cur)
				b.lineTo(p)
				cur, lastCtrl = p, p
			case 'C', 'S':
				var c1 point
				if upper == 'S' {
					c1 = cur
					if prev := lastCmd &^ 0x20; prev == 'C' || prev == 'S' {
						c1 = cur.add(cur.sub(lastCtrl))
					}
				} else {
					p, err := nextPoint(rel)
					if err != nil {
						return nil, err
					}
					c1 = p
				}
				c2, err := nextPoint(rel)
				if err != nil {
					return nil, err
				}
				p, err := nextPoint(rel)
				if err != nil {
					return nil, err
				}
				b.ensureStarted(cur)
				b.cubicTo(c1, c2, p)
				cur, lastCtrl = p, c2
			case 'Q', 'T':
				var q point
				if upper == 'T' {
					q = cur
					if prev := lastCmd &^ 0x20; prev == 'Q' || prev == 'T' {
						q = cur.add(cur.sub(lastCtrl))
					}
				} else {
					p, err := nextPoint(rel)
					if err != nil {
						return nil, err
					}
					q = p
				}
				p, err := nextPoint(rel)
				if err != nil {
					return nil, err
				}
				b.ensureStarted(cur)
				b.cubicTo(lerp(cur, q, 2.0/3), lerp(p, q, 2.0/3), p)
				cur, lastCtrl = p, q
			case 'A':
				rx, err := next()
				if err != nil {
					return nil, err
				}
				ry, err := next()
				if err != nil {
					return nil, err
				}
				rot, err := next()
				if err != nil {
					return nil, err
				}
				large, err := next()
				if err != nil {
					return nil, err
				}
				sweep, err := next()
				if err != nil {
					return nil, err
				}
				p, err := nextPoint(rel)
				if err != nil {
					return nil, err
				}
				b.ensureStarted(cur)
				for _, seg := range arcToCubics(cur, p, rx, ry, rot, large != 0, sweep != 0) {
					b.cubicTo(seg[0], seg[1], seg[2])
				}
				cur, lastCtrl = p, p
			case 'Z':
				b.ensureStarted(cur)
				b.close()
				cur, lastCtrl = start, start
			default:
				return nil, fmt.Errorf("path %q: unknown command %c", d, cmd)
			}
			lastCmd = cmd
			if upper == 'Z' {
				break
			}
		}
	}
	return b.finish(), nil
}

// ensureStarted re-opens a subpath at p after a Z that was not followed by M.
func (b *builder) ensureStarted(p point) {
	if b.cur == nil {
		b.cur = &subpath{Nodes: []node{{V: p, In: p, Out: p}}}
	}
}

type pathToken struct {
	cmd byte
	num float64
}

func tokenizePath(d string) ([]pathToken, error) {
	var out []pathToken
	// Arc flags may be written without separators ("a1 1 0 011 1"): after an
	// A/a command, the 4th and 5th numbers of each 7-number group are single
	// digits.
	argIndex, inArc := 0, false
	for i := 0; i < len(d); {
		c := d[i]
		switch {
		case c == ' ' || c == ',' || c == '\t' || c == '\n' || c == '\r':
			i++
		case strings.IndexByte("MmLlHhVvCcSsQqTtAaZz", c) >= 0:
			out = append(out, pathToken{cmd: c})
			inArc = c == 'A' || c == 'a'
			argIndex = 0
			i++
		default:
			if inArc && (argIndex%7 == 3 || argIndex%7 == 4) && (c == '0' || c == '1') {
				out = append(out, pathToken{num: float64(c - '0')})
				argIndex++
				i++
				continue
			}
			j := i
			if d[j] == '+' || d[j] == '-' {
				j++
			}
			dot := false
			digits := 0
			for j < len(d) && (d[j] >= '0' && d[j] <= '9' || d[j] == '.' && !dot) {
				if d[j] == '.' {
					dot = true
				} else {
					digits++
				}
				j++
			}
			if j < len(d) && (d[j] == 'e' || d[j] == 'E') {
				k := j + 1
				if k < len(d) && (d[k] == '+' || d[k] == '-') {
					k++
				}
				if k < len(d) && d[k] >= '0' && d[k] <= '9' {
					for k < len(d) && d[k] >= '0' && d[k] <= '9' {
						k++
					}
					j = k
				}
			}
			if digits == 0 {
				return nil, fmt.Errorf("path %q: unexpected %q", d, string(c))
			}
			v, err := strconv.ParseFloat(d[i:j], 64)
			if err != nil {
				return nil, fmt.Errorf("path %q: %w", d, err)
			}
			out = append(out, pathToken{num: v})
			argIndex++
			i = j
		}
	}
	return out, nil
}

// arcToCubics converts an SVG elliptical arc into cubic segments of at most
// 90 degrees each ([c1, c2, end] per segment).
func arcToCubics(p0, p1 point, rx, ry, phiDeg float64, large, sweep bool) [][3]point {
	if p0.near(p1) {
		return nil
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		return [][3]point{{p0, p1, p1}}
	}
	phi := phiDeg * math.Pi / 180
	cos, sin := math.Cos(phi), math.Sin(phi)
	dx, dy := (p0.X-p1.X)/2, (p0.Y-p1.Y)/2
	x1p := cos*dx + sin*dy
	y1p := -sin*dx + cos*dy
	if l := x1p*x1p/(rx*rx) + y1p*y1p/(ry*ry); l > 1 {
		s := math.Sqrt(l)
		rx, ry = rx*s, ry*s
	}
	num := rx*rx*ry*ry - rx*rx*y1p*y1p - ry*ry*x1p*x1p
	den := rx*rx*y1p*y1p + ry*ry*x1p*x1p
	k := 0.0
	if den != 0 && num > 0 {
		k = math.Sqrt(num / den)
	}
	if large == sweep {
		k = -k
	}
	cxp, cyp := k*rx*y1p/ry, -k*ry*x1p/rx
	cx := cos*cxp - sin*cyp + (p0.X+p1.X)/2
	cy := sin*cxp + cos*cyp + (p0.Y+p1.Y)/2
	angle := func(ux, uy, vx, vy float64) float64 {
		return math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy)
	}
	theta1 := angle(1, 0, (x1p-cxp)/rx, (y1p-cyp)/ry)
	delta := angle((x1p-cxp)/rx, (y1p-cyp)/ry, (-x1p-cxp)/rx, (-y1p-cyp)/ry)
	if !sweep && delta > 0 {
		delta -= 2 * math.Pi
	} else if sweep && delta < 0 {
		delta += 2 * math.Pi
	}
	n := int(math.Ceil(math.Abs(delta)/(math.Pi/2) - 1e-9))
	if n < 1 {
		n = 1
	}
	step := delta / float64(n)
	t := 4.0 / 3 * math.Tan(step/4)
	at := func(a float64) (point, point) {
		ca, sa := math.Cos(a), math.Sin(a)
		pt := point{cx + rx*ca*cos - ry*sa*sin, cy + rx*ca*sin + ry*sa*cos}
		deriv := point{-rx*sa*cos - ry*ca*sin, -rx*sa*sin + ry*ca*cos}
		return pt, deriv
	}
	out := make([][3]point, 0, n)
	a := theta1
	for s := 0; s < n; s++ {
		pa, da := at(a)
		pb, db := at(a + step)
		if s == n-1 {
			pb = p1
		}
		out = append(out, [3]point{pa.add(da.mul(t)), pb.sub(db.mul(t)), pb})
		a += step
	}
	return out
}

// ---- transforms ----

func parseTransform(s string) (affine, error) {
	m := identity()
	rest := strings.TrimSpace(s)
	for rest != "" {
		open := strings.IndexByte(rest, '(')
		end := strings.IndexByte(rest, ')')
		if open < 0 || end < open {
			return m, fmt.Errorf("bad transform %q", s)
		}
		name := strings.TrimSpace(rest[:open])
		args := numbers(rest[open+1 : end])
		rest = strings.TrimLeft(rest[end+1:], " ,")
		var t affine
		switch {
		case name == "translate" && (len(args) == 1 || len(args) == 2):
			ty := 0.0
			if len(args) == 2 {
				ty = args[1]
			}
			t = affine{a: 1, d: 1, e: args[0], f: ty}
		case name == "scale" && (len(args) == 1 || len(args) == 2):
			sy := args[0]
			if len(args) == 2 {
				sy = args[1]
			}
			t = affine{a: args[0], d: sy}
		case name == "rotate" && (len(args) == 1 || len(args) == 3):
			r := args[0] * math.Pi / 180
			t = affine{a: math.Cos(r), b: math.Sin(r), c: -math.Sin(r), d: math.Cos(r)}
			if len(args) == 3 {
				to := affine{a: 1, d: 1, e: args[1], f: args[2]}
				back := affine{a: 1, d: 1, e: -args[1], f: -args[2]}
				t = to.mulAffine(t).mulAffine(back)
			}
		case name == "matrix" && len(args) == 6:
			t = affine{args[0], args[1], args[2], args[3], args[4], args[5]}
		default:
			return m, fmt.Errorf("unsupported transform %q", name)
		}
		m = m.mulAffine(t)
	}
	return m, nil
}

func numbers(s string) []float64 {
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' })
	out := make([]float64, 0, len(fields))
	for _, f := range fields {
		v, err := strconv.ParseFloat(f, 64)
		if err != nil {
			return nil
		}
		out = append(out, v)
	}
	return out
}
