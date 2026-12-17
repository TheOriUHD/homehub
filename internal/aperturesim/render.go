package aperturesim

// A tiny ray tracer for the sim's camera stills. Every scene is built from
// boxes, ellipsoids, cylinders and a ground plane with procedural materials,
// lit by a sun and sky (outdoors) or point lights (indoors), with soft
// shadows and a little ambient occlusion. The post pass makes it read as
// CCTV: lens barrel, soft optics, grading, vignette, sensor grain, the
// burned-in OSD and a moderate JPEG quality. Nothing is downloaded and no
// image of a real place is used — everything is generated here.

import (
	"math"
	"runtime"
	"sort"
	"sync"
)

type vec [3]float64

func (a vec) add(b vec) vec     { return vec{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }
func (a vec) sub(b vec) vec     { return vec{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func (a vec) mul(s float64) vec { return vec{a[0] * s, a[1] * s, a[2] * s} }
func (a vec) had(b vec) vec     { return vec{a[0] * b[0], a[1] * b[1], a[2] * b[2]} }
func (a vec) dot(b vec) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a vec) cross(b vec) vec {
	return vec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func (a vec) len() float64        { return math.Sqrt(a.dot(a)) }
func (a vec) norm() vec           { return a.mul(1 / a.len()) }
func mix(a, b vec, t float64) vec { return a.mul(1 - t).add(b.mul(t)) }
func rgb(r, g, b float64) vec     { return vec{r, g, b} }
func gray(v float64) vec          { return vec{v, v, v} }
func clamp01(x float64) float64   { return math.Max(0, math.Min(1, x)) }
func smooth(a, b, x float64) float64 {
	t := clamp01((x - a) / (b - a))
	return t * t * (3 - 2*t)
}

// ---- noise ------------------------------------------------------------------

func hashi(x, y, z int64) uint64 {
	h := uint64(x)*0x9E3779B97F4A7C15 ^ uint64(y)*0xC2B2AE3D27D4EB4F ^ uint64(z)*0x165667B19E3779F9
	h ^= h >> 31
	h *= 0xBF58476D1CE4E5B9
	h ^= h >> 29
	return h
}

func hash01(x, y, z int64) float64 { return float64(hashi(x, y, z)>>11) / float64(1<<53) }

func vnoise(x, y, z float64) float64 {
	fx, fy, fz := math.Floor(x), math.Floor(y), math.Floor(z)
	ix, iy, iz := int64(fx), int64(fy), int64(fz)
	tx, ty, tz := x-fx, y-fy, z-fz
	tx, ty, tz = tx*tx*(3-2*tx), ty*ty*(3-2*ty), tz*tz*(3-2*tz)
	l := func(a, b, t float64) float64 { return a + (b-a)*t }
	c := func(dx, dy, dz int64) float64 { return hash01(ix+dx, iy+dy, iz+dz) }
	return l(
		l(l(c(0, 0, 0), c(1, 0, 0), tx), l(c(0, 1, 0), c(1, 1, 0), tx), ty),
		l(l(c(0, 0, 1), c(1, 0, 1), tx), l(c(0, 1, 1), c(1, 1, 1), tx), ty), tz)
}

// fbm is fractal value noise in [0,1].
func fbm(p vec, oct int) float64 {
	sum, amp, norm := 0.0, 1.0, 0.0
	for i := 0; i < oct; i++ {
		sum += vnoise(p[0], p[1], p[2]) * amp
		norm += amp
		amp *= 0.5
		p = p.mul(2.03)
	}
	return sum / norm
}

type rnd struct{ s uint64 }

func (r *rnd) f() float64 {
	r.s ^= r.s << 13
	r.s ^= r.s >> 7
	r.s ^= r.s << 17
	return float64(r.s>>11) / float64(1<<53)
}

// ---- shapes -----------------------------------------------------------------

type shape interface {
	hit(o, d vec, tmax float64) (float64, vec, bool)
}

type box struct{ lo, hi vec }

func (b box) hit(o, d vec, tmax float64) (float64, vec, bool) {
	t0, t1 := 1e-6, tmax
	var n vec
	for a := 0; a < 3; a++ {
		inv := 1 / d[a]
		ta, tb := (b.lo[a]-o[a])*inv, (b.hi[a]-o[a])*inv
		s := -1.0
		if ta > tb {
			ta, tb, s = tb, ta, 1
		}
		if ta > t0 {
			t0 = ta
			n = vec{}
			n[a] = s
		}
		if tb < t1 {
			t1 = tb
		}
		if t0 > t1 {
			return 0, n, false
		}
	}
	if n == (vec{}) {
		return 0, n, false
	}
	return t0, n, true
}

type ellipsoid struct{ c, r vec }

func (e ellipsoid) hit(o, d vec, tmax float64) (float64, vec, bool) {
	inv := vec{1 / e.r[0], 1 / e.r[1], 1 / e.r[2]}
	oc, dd := o.sub(e.c).had(inv), d.had(inv)
	a, b, c := dd.dot(dd), oc.dot(dd), oc.dot(oc)-1
	disc := b*b - a*c
	if disc < 0 {
		return 0, vec{}, false
	}
	sq := math.Sqrt(disc)
	t := (-b - sq) / a
	if t < 1e-6 {
		t = (-b + sq) / a
	}
	if t < 1e-6 || t > tmax {
		return 0, vec{}, false
	}
	p := o.add(d.mul(t)).sub(e.c)
	return t, p.had(inv).had(inv).norm(), true
}

// cylinder along axis ax, from base (on the axis) for h, radius r.
type cylinder struct {
	ax   int
	base vec
	r, h float64
}

func (c cylinder) hit(o, d vec, tmax float64) (float64, vec, bool) {
	i, j := (c.ax+1)%3, (c.ax+2)%3
	best, bn, ok := tmax, vec{}, false
	ox, oy, dx, dy := o[i]-c.base[i], o[j]-c.base[j], d[i], d[j]
	a := dx*dx + dy*dy
	if a > 1e-12 {
		b, cc := ox*dx+oy*dy, ox*ox+oy*oy-c.r*c.r
		disc := b*b - a*cc
		if disc >= 0 {
			sq := math.Sqrt(disc)
			for _, t := range []float64{(-b - sq) / a, (-b + sq) / a} {
				if t > 1e-6 && t < best {
					y := o[c.ax] + d[c.ax]*t - c.base[c.ax]
					if y >= 0 && y <= c.h {
						best, ok = t, true
						bn = vec{}
						bn[i], bn[j] = (ox+dx*t)/c.r, (oy+dy*t)/c.r
						break
					}
				}
			}
		}
	}
	if d[c.ax] != 0 {
		for k, cap := range []float64{c.base[c.ax], c.base[c.ax] + c.h} {
			t := (cap - o[c.ax]) / d[c.ax]
			if t > 1e-6 && t < best {
				x, y := ox+dx*t, oy+dy*t
				if x*x+y*y <= c.r*c.r {
					best, ok = t, true
					bn = vec{}
					bn[c.ax] = float64(2*k - 1)
				}
			}
		}
	}
	return best, bn, ok
}

type plane struct{ y float64 }

func (p plane) hit(o, d vec, tmax float64) (float64, vec, bool) {
	if d[1] >= 0 {
		return 0, vec{}, false
	}
	t := (p.y - o[1]) / d[1]
	if t < 1e-6 || t > tmax {
		return 0, vec{}, false
	}
	return t, vec{0, 1, 0}, true
}

// ---- scene ------------------------------------------------------------------

type albedo func(p, n vec) vec

type object struct {
	s      shape
	alb    albedo
	gloss  float64 // environment reflection at normal incidence
	emit   vec     // self-lit (lamps); skips lighting
	shadow bool    // false: casts no shadow (lamps)
	// bump perturbs the normal with noise (foliage, lawn).
	bump, bumpFreq float64
}

type light struct {
	pos, col vec
	size     vec  // jitter extent (area light)
	fill     bool // no shadows: stands in for bounce light
	down     bool // ceiling fixture: emits downwards only
}

type scene struct {
	objs []object

	eye, look vec
	hfov      float64 // degrees
	barrel    float64

	sky              func(d vec) vec // nil for enclosed rooms
	sunDir, sunCol   vec
	sunSoft          float64
	skyAmb, gndAmb   vec
	ambient          vec // indoor flat ambient
	lights           []light
	aoRays           int
	aoDist, aoAmount float64
	haze             float64
	hazeCol          vec
	irLamp           float64 // IR illuminator at the camera (night mode)

	nodes     []bvhNode
	unbounded []int
}

func (s *scene) add(sh shape, a albedo) *object {
	s.objs = append(s.objs, object{s: sh, alb: a, shadow: true})
	return &s.objs[len(s.objs)-1]
}

func (s *scene) box(lo, hi vec, a albedo) *object { return s.add(box{lo, hi}, a) }

func flat(c vec) albedo { return func(vec, vec) vec { return c } }

type hitRec struct {
	t   float64
	n   vec
	obj *object
}

// ---- BVH ----------------------------------------------------------------------

type bvhNode struct {
	lo, hi      vec
	left, right int // child nodes; -1 on leaves
	objs        []int
}

func boundsOf(sh shape) (vec, vec, bool) {
	switch v := sh.(type) {
	case box:
		return v.lo, v.hi, true
	case ellipsoid:
		return v.c.sub(v.r), v.c.add(v.r), true
	case cylinder:
		lo, hi := v.base.sub(vec{v.r, v.r, v.r}), v.base.add(vec{v.r, v.r, v.r})
		lo[v.ax], hi[v.ax] = v.base[v.ax], v.base[v.ax]+v.h
		return lo, hi, true
	case convex:
		return v.lo, v.hi, true
	}
	return vec{}, vec{}, false
}

func (s *scene) build() {
	s.nodes = s.nodes[:0]
	s.unbounded = s.unbounded[:0]
	var idx []int
	for i := range s.objs {
		if _, _, ok := boundsOf(s.objs[i].s); ok {
			idx = append(idx, i)
		} else {
			s.unbounded = append(s.unbounded, i)
		}
	}
	if len(idx) > 0 {
		s.buildNode(idx)
	}
}

func (s *scene) buildNode(idx []int) int {
	lo, hi := vec{1e18, 1e18, 1e18}, vec{-1e18, -1e18, -1e18}
	for _, i := range idx {
		a, b, _ := boundsOf(s.objs[i].s)
		lo, hi = mn(lo, a), mx(hi, b)
	}
	me := len(s.nodes)
	s.nodes = append(s.nodes, bvhNode{lo: lo, hi: hi, left: -1, right: -1})
	if len(idx) <= 2 {
		s.nodes[me].objs = idx
		return me
	}
	ext := hi.sub(lo)
	ax := 0
	if ext[1] > ext[ax] {
		ax = 1
	}
	if ext[2] > ext[ax] {
		ax = 2
	}
	cen := func(i int) float64 {
		a, b, _ := boundsOf(s.objs[i].s)
		return a[ax] + b[ax]
	}
	sorted := append([]int(nil), idx...)
	sort.Slice(sorted, func(a, b int) bool { return cen(sorted[a]) < cen(sorted[b]) })
	half := len(sorted) / 2
	l := s.buildNode(sorted[:half])
	r := s.buildNode(sorted[half:])
	s.nodes[me].left, s.nodes[me].right = l, r
	return me
}

func slab(lo, hi, o, inv vec, tmax float64) bool {
	t0, t1 := 0.0, tmax
	for a := 0; a < 3; a++ {
		ta, tb := (lo[a]-o[a])*inv[a], (hi[a]-o[a])*inv[a]
		if ta > tb {
			ta, tb = tb, ta
		}
		if ta > t0 {
			t0 = ta
		}
		if tb < t1 {
			t1 = tb
		}
		if t0 > t1 {
			return false
		}
	}
	return true
}

// walk visits the objects whose node boxes the ray can reach before
// *tmax; visit returns true to stop.
func (s *scene) walk(o, d vec, tmax *float64, visit func(i int) bool) {
	for _, i := range s.unbounded {
		if visit(i) {
			return
		}
	}
	if len(s.nodes) == 0 {
		return
	}
	inv := vec{1 / d[0], 1 / d[1], 1 / d[2]}
	var stack [64]int
	sp := 1
	for sp > 0 {
		sp--
		nd := &s.nodes[stack[sp]]
		if !slab(nd.lo, nd.hi, o, inv, *tmax) {
			continue
		}
		if nd.left < 0 {
			for _, i := range nd.objs {
				if visit(i) {
					return
				}
			}
			continue
		}
		stack[sp], stack[sp+1] = nd.left, nd.right
		sp += 2
	}
}

func (s *scene) trace(o, d vec, tmax float64) (hitRec, bool) {
	best := hitRec{t: tmax}
	ok := false
	s.walk(o, d, &best.t, func(i int) bool {
		ob := &s.objs[i]
		if t, n, hit := ob.s.hit(o, d, best.t); hit && t < best.t {
			best, ok = hitRec{t, n, ob}, true
		}
		return false
	})
	return best, ok
}

func (s *scene) occluded(o, d vec, tmax float64) bool {
	found := false
	s.walk(o, d, &tmax, func(i int) bool {
		ob := &s.objs[i]
		if !ob.shadow {
			return false
		}
		if t, _, hit := ob.s.hit(o, d, tmax); hit && t < tmax {
			found = true
		}
		return found
	})
	return found
}

// ---- convex polyhedra (prisms: car bodies, gable roofs) --------------------------

type halfspace struct {
	n vec
	d float64 // inside: n·p <= d
}

type convex struct {
	hs     []halfspace
	lo, hi vec
}

func (c convex) hit(o, d vec, tmax float64) (float64, vec, bool) {
	t0, t1 := 1e-6, tmax
	var nn vec
	for _, h := range c.hs {
		den, dist := h.n.dot(d), h.d-h.n.dot(o)
		if math.Abs(den) < 1e-12 {
			if dist < 0 {
				return 0, nn, false
			}
			continue
		}
		t := dist / den
		if den < 0 {
			if t > t0 {
				t0, nn = t, h.n
			}
		} else if t < t1 {
			t1 = t
		}
		if t0 > t1 {
			return 0, nn, false
		}
	}
	if nn == (vec{}) {
		return 0, nn, false
	}
	return t0, nn, true
}

// prism extrudes a convex 2D outline (a, b) between w0 and w1, placed in
// the world by P.
func prism(poly [][2]float64, w0, w1 float64, P func(a, b, w float64) vec) convex {
	var pts []vec
	for _, q := range poly {
		pts = append(pts, P(q[0], q[1], w0), P(q[0], q[1], w1))
	}
	var cen vec
	lo, hi := vec{1e18, 1e18, 1e18}, vec{-1e18, -1e18, -1e18}
	for _, p := range pts {
		cen = cen.add(p.mul(1 / float64(len(pts))))
		lo, hi = mn(lo, p), mx(hi, p)
	}
	plane := func(a, b, c vec) halfspace {
		n := b.sub(a).cross(c.sub(a)).norm()
		h := halfspace{n, n.dot(a)}
		if n.dot(cen) > h.d {
			h = halfspace{n.mul(-1), -h.d}
		}
		return h
	}
	var c convex
	for i := range poly {
		j := (i + 1) % len(poly)
		c.hs = append(c.hs, plane(pts[2*i], pts[2*j], pts[2*i+1]))
	}
	c.hs = append(c.hs, plane(pts[0], pts[2], pts[4]), plane(pts[1], pts[3], pts[5]))
	c.lo, c.hi = lo, hi
	return c
}

func hemi(n vec, r *rnd) vec {
	// cosine-weighted direction around n
	u1, u2 := r.f(), r.f()
	rr, phi := math.Sqrt(u1), 2*math.Pi*u2
	x, y, z := rr*math.Cos(phi), rr*math.Sin(phi), math.Sqrt(1-u1)
	a := vec{1, 0, 0}
	if math.Abs(n[0]) > 0.9 {
		a = vec{0, 1, 0}
	}
	t := a.cross(n).norm()
	b := n.cross(t)
	return t.mul(x).add(b.mul(y)).add(n.mul(z))
}

func (s *scene) shade(o, d vec, depth int, r *rnd) vec {
	h, ok := s.trace(o, d, 1e6)
	if !ok {
		if s.sky != nil {
			return s.sky(d)
		}
		return vec{}
	}
	p := o.add(d.mul(h.t))
	n := h.n
	if n.dot(d) > 0 {
		n = n.mul(-1)
	}
	if h.obj.emit != (vec{}) {
		return h.obj.emit
	}
	if b := h.obj.bump; b > 0 {
		q := p.mul(h.obj.bumpFreq)
		n = n.add(vec{vnoise(q[0], q[1], q[2]) - 0.5, vnoise(q[0]+17, q[1], q[2]) - 0.5, vnoise(q[0], q[1]+31, q[2]) - 0.5}.mul(2 * b)).norm()
		if n.dot(d) > 0 {
			n = n.sub(d.mul(1.01 * n.dot(d))).norm()
		}
	}
	alb := h.obj.alb(p, n)
	po := p.add(n.mul(1e-4))

	ao := 1.0
	if s.aoRays > 0 && depth == 0 {
		occ := 0
		for k := 0; k < s.aoRays; k++ {
			if s.occluded(po, hemi(n, r), s.aoDist) {
				occ++
			}
		}
		ao = 1 - s.aoAmount*float64(occ)/float64(s.aoRays)
	}

	var lit vec
	if s.sunCol != (vec{}) {
		sd := s.sunDir.add(vec{(r.f() - 0.5) * s.sunSoft, (r.f() - 0.5) * s.sunSoft, (r.f() - 0.5) * s.sunSoft}).norm()
		if ndl := n.dot(sd); ndl > 0 && !s.occluded(po, sd, 1e6) {
			lit = lit.add(s.sunCol.mul(ndl))
		}
		up := 0.5 + 0.5*n[1]
		lit = lit.add(mix(s.gndAmb, s.skyAmb, up).mul(ao))
	}
	lit = lit.add(s.ambient.mul(ao))
	for _, l := range s.lights {
		lp := l.pos.add(vec{(r.f() - 0.5) * l.size[0], (r.f() - 0.5) * l.size[1], (r.f() - 0.5) * l.size[2]})
		ld := lp.sub(p)
		dist := ld.len()
		ld = ld.mul(1 / dist)
		// the clamp keeps surfaces right next to a lamp from sparkling
		lobe := 1.0
		if l.down {
			lobe = clamp01(ld[1]*1.2 + 0.1)
		}
		if ndl := n.dot(ld) * lobe; ndl > 0 && (l.fill || !s.occluded(po, ld, dist-0.05)) {
			lit = lit.add(l.col.mul(ndl / math.Max(dist*dist, 0.5)))
		}
	}
	if s.irLamp > 0 {
		// The illuminator sits on the lens: no shadows seen, falls off
		// with distance, brightest straight ahead.
		ld := s.eye.sub(p)
		dist := ld.len()
		ndl := math.Max(0, n.dot(ld.mul(1/dist)))
		cone := math.Pow(math.Max(0, d.dot(s.look.sub(s.eye).norm())), 4)
		lit = lit.add(gray(s.irLamp * ndl * (0.25 + 0.75*cone) / math.Max(dist*dist, 2.5)).mul(0.5 + 0.5*ao))
	}
	c := alb.had(lit)

	if h.obj.gloss > 0 && depth == 0 {
		cos := math.Abs(n.dot(d))
		f := h.obj.gloss + (1-h.obj.gloss)*math.Pow(1-cos, 5)*0.6
		rd := d.sub(n.mul(2 * d.dot(n)))
		c = mix(c, s.shade(po, rd, 1, r), f)
	}
	if s.haze > 0 {
		c = mix(c, s.hazeCol, 1-math.Exp(-h.t*s.haze))
	}
	return c
}

// render traces the scene into a linear-light buffer.
func (s *scene) render(w, h int, seed uint64) []vec {
	s.build()
	out := make([]vec, w*h)
	fwd := s.look.sub(s.eye).norm()
	right := fwd.cross(vec{0, 1, 0}).norm()
	up := right.cross(fwd)
	tanH := math.Tan(s.hfov * math.Pi / 360)
	aspect := float64(h) / float64(w)

	workers := runtime.GOMAXPROCS(0)
	var wg sync.WaitGroup
	for wk := 0; wk < workers; wk++ {
		wg.Add(1)
		go func(wk int) {
			defer wg.Done()
			for y := wk; y < h; y += workers {
				for x := 0; x < w; x++ {
					r := rnd{s: hashi(int64(x), int64(y), int64(seed)) | 1}
					u := (2*(float64(x)+r.f())/float64(w) - 1)
					v := (1 - 2*(float64(y)+r.f())/float64(h)) * aspect
					k := 1 + s.barrel*(u*u+v*v)
					d := fwd.add(right.mul(u * k * tanH)).add(up.mul(v * k * tanH)).norm()
					out[y*w+x] = s.shade(s.eye, d, 0, &r)
				}
			}
		}(wk)
	}
	wg.Wait()
	return out
}
