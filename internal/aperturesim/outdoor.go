package aperturesim

// The three outdoor scenes and their props. Looking down +z, +x is on
// the left of the picture.

import "math"

// car is a parked hatchback: long axis along x or z, nose at +l.
func (s *scene) car(cx, cz float64, alongX bool, paint vec) {
	P := func(l, y, w float64) vec {
		if alongX {
			return vec{cx + l, y, cz + w}
		}
		return vec{cx + w, y, cz + l}
	}
	B := func(l0, y0, w0, l1, y1, w1 float64, a albedo) *object {
		p0, p1 := P(l0, y0, w0), P(l1, y1, w1)
		return s.box(mn(p0, p1), mx(p0, p1), a)
	}
	ax := 0 // the width axis: flank normals, wheel axles
	if alongX {
		ax = 2
	}
	local := func(p vec) float64 {
		if alongX {
			return p[0] - cx
		}
		return p[2] - cz
	}
	body := func(p, n vec) vec {
		if p[1] < 0.5 {
			return gray(0.04)
		}
		c := paint.mul(0.93 + 0.07*fbm(p.mul(3), 2))
		// a door seam and the shoulder crease on the flanks
		if math.Abs(n[ax]) > 0.5 && (math.Abs(local(p)-0.2) < 0.008 || math.Abs(local(p)+1.0) < 0.008 || math.Abs(p[1]-0.8) < 0.006) {
			return c.mul(0.45)
		}
		return c
	}
	b := s.add(prism([][2]float64{{-2.15, 0.46}, {2.15, 0.46}, {2.22, 0.58}, {2.08, 0.82}, {0.95, 0.95}, {-1.85, 1.0}, {-2.18, 0.88}, {-2.22, 0.55}}, -0.88, 0.88, P), body)
	b.gloss = 0.07
	cabin := func(p, n vec) vec {
		if n[1] > 0.85 {
			return paint.mul(0.95)
		}
		l := local(p)
		if math.Abs(n[ax]) > 0.5 && (math.Abs(l+0.42) < 0.07 || p[1] < 1.0) {
			return gray(0.02) // B-pillar and the window seal
		}
		return gray(0.025)
	}
	c := s.add(prism([][2]float64{{0.95, 0.94}, {0.02, 1.41}, {-1.3, 1.43}, {-1.88, 0.99}}, -0.76, 0.76, P), cabin)
	c.gloss = 0.2
	B(-2.24, 0.7, -0.8, -2.17, 0.84, -0.5, flat(rgb(0.5, 0.04, 0.03))).gloss = 0.3
	B(-2.24, 0.7, 0.5, -2.17, 0.84, 0.8, flat(rgb(0.5, 0.04, 0.03))).gloss = 0.3
	B(2.12, 0.6, -0.78, 2.21, 0.72, -0.48, flat(gray(0.6))).gloss = 0.4
	B(2.12, 0.6, 0.48, 2.21, 0.72, 0.78, flat(gray(0.6))).gloss = 0.4
	B(-2.23, 0.46, -0.24, -2.2, 0.58, 0.24, flat(gray(0.75)))
	B(0.72, 0.96, -1.0, 0.88, 1.06, 0.88, flat(gray(0.04)))
	B(0.72, 0.96, -0.88, 0.88, 1.06, 1.0, flat(gray(0.04)))
	// sills and bumpers below the body line; the wheels sit under it
	B(-1.0, 0.27, -0.84, 1.0, 0.46, 0.84, flat(gray(0.03)))
	B(1.7, 0.24, -0.86, 2.19, 0.46, 0.86, flat(gray(0.04)))
	B(-2.21, 0.26, -0.86, -1.7, 0.46, 0.86, flat(gray(0.04)))
	for _, l := range []float64{-1.38, 1.38} {
		for _, side := range []float64{-0.86, 0.64} {
			lc := l
			wheel := func(p, n vec) vec {
				r := math.Hypot(local(p)-lc, p[1]-0.33)
				if r < 0.21 && math.Abs(n[ax]) > 0.5 {
					spoke := math.Mod(math.Atan2(p[1]-0.33, local(p)-lc)*5/math.Pi+10, 2)
					if r > 0.06 && r < 0.19 && spoke > 1.2 {
						return gray(0.05)
					}
					return gray(0.42)
				}
				return gray(0.035)
			}
			s.add(cylinder{ax: ax, base: P(l, 0.33, side), r: 0.33, h: 0.22}, wheel)
		}
	}
}

func roofTiles(base vec, along func(vec) float64) albedo {
	return func(p, n vec) vec {
		row := math.Floor(p[1] / 0.09)
		t := math.Floor(along(p)/0.3 + 0.5*math.Mod(row, 2))
		c := base.mul(0.8 + 0.4*hash01(int64(row), int64(t), 101)).mul(0.85 + 0.3*fbm(p.mul(0.8), 3))
		if p[1]/0.09-row < 0.18 {
			return c.mul(0.5)
		}
		return c
	}
}

// house is a gable-roofed block. Windows are painted on (background
// houses); ridgeX puts the ridge along x.
func (s *scene) house(x0, z0, x1, z1, wallH, roofH float64, ridgeX bool, wall, roof vec, windows bool) {
	pl := plaster(wall)
	s.box(vec{x0, 0, z0}, vec{x1, wallH, z1}, func(p, n vec) vec {
		if windows && math.Abs(n[1]) < 0.5 {
			u := math.Mod(hor(p)+100, 3.0)
			v := math.Mod(p[1], 2.7)
			if u > 1.0 && u < 2.2 && v > 0.9 && v < 2.15 && p[1] < wallH-0.4 {
				if u < 1.06 || u > 2.14 || v < 0.96 || v > 2.09 {
					return gray(0.8)
				}
				return rgb(0.04, 0.05, 0.06).mul(0.7 + 0.8*hash01(fl(hor(p)/3), fl(p[1]/2.7), 61))
			}
		}
		if p[1] < 0.35 {
			return concrete(gray(0.28))(p, n)
		}
		return pl(p, n)
	})
	const oh = 0.45
	var poly [][2]float64
	var P func(a, b, w float64) vec
	var w0, w1 float64
	along := func(p vec) float64 { return p[2] }
	ax := 2
	if ridgeX {
		mid := (z0 + z1) / 2
		poly = [][2]float64{{z0 - oh, wallH - 0.15}, {z1 + oh, wallH - 0.15}, {mid, wallH + roofH}}
		P = func(a, b, w float64) vec { return vec{w, b, a} }
		w0, w1 = x0-0.25, x1+0.25
		along, ax = func(p vec) float64 { return p[0] }, 0
	} else {
		mid := (x0 + x1) / 2
		poly = [][2]float64{{x0 - oh, wallH - 0.15}, {x1 + oh, wallH - 0.15}, {mid, wallH + roofH}}
		P = func(a, b, w float64) vec { return vec{a, b, w} }
		w0, w1 = z0-0.25, z1+0.25
	}
	tiles := roofTiles(roof, along)
	s.add(prism(poly, w0, w1, P), func(p, n vec) vec {
		if math.Abs(n[ax]) > 0.5 {
			return pl(p, n) // gable end
		}
		if n[1] < 0 {
			return gray(0.3)
		}
		return tiles(p, n)
	})
}

func shrub(s *scene, c, r vec, base vec) {
	o := s.add(ellipsoid{c, r}, foliage(base))
	o.bump = 0.6
	o.bumpFreq = 9
}

// tree is a trunk with a clumped crown; seed varies the shape.
func (s *scene) tree(x, z, h, crown float64, seed int64) {
	s.add(cylinder{ax: 1, base: vec{x, 0, z}, r: 0.06 + 0.04*h/4, h: h * 0.85}, concrete(rgb(0.17, 0.14, 0.11)))
	greens := []vec{rgb(0.06, 0.12, 0.04), rgb(0.08, 0.13, 0.045), rgb(0.05, 0.1, 0.04), rgb(0.09, 0.12, 0.05)}
	shrub(s, vec{x, h, z}, vec{crown * 0.85, crown, crown * 0.85}, greens[seed%4])
	for k := int64(0); k < 6; k++ {
		a := hash01(seed, k, 1)*2*math.Pi + float64(k)
		r := crown * (0.45 + 0.25*hash01(seed, k, 2))
		d := crown * (0.55 + 0.25*hash01(seed, k, 4))
		y := h - crown*0.55 + hash01(seed, k, 3)*crown*1.2
		shrub(s, vec{x + math.Cos(a)*d, y, z + math.Sin(a)*d}, vec{r, r * 0.8, r}, greens[(seed+k+1)%4])
	}
}

// horizon rings the camera with a distant tree line so no scene ends in
// an empty plain.
func (s *scene) horizon() {
	for i := int64(0); i < 56; i++ {
		a := float64(i)/56*2*math.Pi + hash01(i, 0, 77)*0.08
		d := 55 + hash01(i, 1, 77)*25
		r := 4 + hash01(i, 2, 77)*3.5
		c := vec{s.eye[0] + math.Cos(a)*d, r * (0.9 + hash01(i, 3, 77)*0.6), s.eye[2] + math.Sin(a)*d}
		shrub(s, c, vec{r, r * 1.1, r}, rgb(0.05, 0.09, 0.04))
		shrub(s, c.add(vec{r * 0.7, -r * 0.3, 0}), vec{r * 0.8, r * 0.9, r * 0.8}, rgb(0.06, 0.1, 0.045))
	}
}

func (s *scene) hedge(lo, hi vec) {
	h := s.box(lo, hi, foliage(rgb(0.055, 0.11, 0.04)))
	h.bump, h.bumpFreq = 0.7, 10
}

func (s *scene) lawn() {
	l := s.add(plane{0}, grass)
	l.bump, l.bumpFreq = 0.45, 30
	s.horizon()
}

// ---- scenes ---------------------------------------------------------------------

func frontDoor(ev bool) *scene {
	s := &scene{eye: vec{3.4, 2.8, 4.8}, look: vec{-0.9, 0.7, 0.9}, hfov: 98, barrel: 0.09}
	s.outdoor(ev, vec{-0.45, 0.8, 0.55})
	s.lawn()
	// clinker facade with a plinth, two storeys, gable roof along x
	s.box(vec{-11, 0, -9}, vec{11, 5.6, 0}, func(p, n vec) vec {
		if p[1] < 0.42 {
			return concrete(gray(0.26))(p, n)
		}
		return brick(p, n)
	})
	s.add(prism([][2]float64{{-9.5, 5.45}, {0.5, 5.45}, {-4.5, 8.6}}, -11.3, 11.3, func(a, b, w float64) vec { return vec{w, b, a} }), roofTiles(rgb(0.16, 0.16, 0.17), func(p vec) float64 { return p[0] }))
	s.box(vec{-11.3, 5.3, 0}, vec{11.3, 5.45, 0.5}, flat(gray(0.85)))
	s.add(cylinder{ax: 1, base: vec{3.4, 0, 0.12}, r: 0.05, h: 5.35}, flat(gray(0.42))).gloss = 0.1
	s.box(vec{-11, 0, 0}, vec{11, 0.02, 0.45}, func(p, n vec) vec {
		return gray(0.45).mul(0.5 + 0.9*hash01(fl(p[0]*60), fl(p[2]*60), 8))
	})
	// steps and mat
	s.box(vec{-1.15, 0, 0}, vec{1.15, 0.15, 1.35}, concrete(gray(0.5)))
	s.box(vec{-0.95, 0.15, 0}, vec{0.95, 0.3, 0.72}, concrete(gray(0.52)))
	s.box(vec{-0.45, 0.3, 0.1}, vec{0.45, 0.318, 0.62}, func(p, n vec) vec {
		return rgb(0.2, 0.14, 0.08).mul(0.6 + 0.8*hash01(fl(p[0]*120), fl(p[2]*40), 3))
	})
	// door: frame, leaf with a frosted glass strip, long handle
	s.box(vec{-0.66, 0.3, -0.02}, vec{0.66, 2.46, 0.05}, flat(gray(0.06)))
	s.box(vec{-0.52, 0.32, 0.05}, vec{0.52, 2.34, 0.08}, func(p, n vec) vec {
		if p[0] > 0.18 && p[0] < 0.3 && p[1] > 0.55 && p[1] < 2.1 {
			return gray(0.55).mul(0.9 + 0.15*fbm(p.mul(12), 2))
		}
		return planks(rgb(0.16, 0.1, 0.06), func(p vec) float64 { return p[0] }, func(p vec) float64 { return p[1] }, 0.13, 0.004, 0)(p, n)
	})
	s.box(vec{-0.4, 0.95, 0.08}, vec{-0.37, 1.65, 0.13}, flat(gray(0.6))).gloss = 0.3
	// canopy, lamp, house number, letterbox
	s.box(vec{-1.25, 2.62, 0}, vec{1.25, 2.72, 1.3}, flat(gray(0.62)))
	s.box(vec{0.82, 1.75, 0}, vec{0.98, 2.02, 0.13}, flat(gray(0.05)))
	s.box(vec{0.85, 1.79, 0.13}, vec{0.95, 1.98, 0.135}, flat(gray(0.75)))
	s.box(vec{-1.05, 1.62, 0}, vec{-0.82, 1.82, 0.015}, flat(gray(0.1)))
	s.box(vec{-1.0, 0.95, 0}, vec{-0.7, 1.35, 0.1}, flat(gray(0.2))).gloss = 0.1
	// windows, ground and upper floor
	for _, w := range [][4]float64{{-3.9, -2.0, 0.95, 2.3}, {1.75, 2.55, 0.95, 2.3}, {-3.9, -2.0, 3.3, 4.65}, {-0.7, 0.7, 3.3, 4.65}, {1.75, 2.55, 3.3, 4.65}} {
		s.box(vec{w[0], w[2], 0}, vec{w[1], w[3], 0.06}, flat(gray(0.82)))
		s.box(vec{w[0] + 0.07, w[2] + 0.07, 0.06}, vec{w[1] - 0.07, w[3] - 0.07, 0.065}, flat(gray(0.03))).gloss = 0.3
		if w[1]-w[0] > 1.2 {
			mid := (w[0] + w[1]) / 2
			s.box(vec{mid - 0.035, w[2], 0.06}, vec{mid + 0.035, w[3], 0.07}, flat(gray(0.82)))
		}
		s.box(vec{w[0] - 0.06, w[2] - 0.05, 0}, vec{w[1] + 0.06, w[2], 0.16}, flat(gray(0.5)))
	}
	// path, pots, side hedge, front hedge, street
	s.box(vec{-0.7, 0, 1.35}, vec{0.7, 0.025, 16}, pavers(rgb(0.48, 0.44, 0.38), 0.3, 0.2, 0.008, 0.35, false))
	for _, x := range []float64{-1.5, 1.5} {
		s.add(cylinder{ax: 1, base: vec{x, 0, 0.5}, r: 0.23, h: 0.55}, concrete(gray(0.12)))
		shrub(s, vec{x, 0.92, 0.5}, vec{0.3, 0.45, 0.3}, rgb(0.07, 0.14, 0.05))
	}
	s.hedge(vec{-9.0, 0, 0}, vec{-8.1, 1.7, 9.6})
	s.hedge(vec{-9, 0, 9.2}, vec{-1.0, 1.15, 10.0})
	s.hedge(vec{1.0, 0, 9.2}, vec{12, 1.15, 10.0})
	shrub(s, vec{-4.5, 0.35, 1.0}, vec{0.7, 0.45, 0.5}, rgb(0.08, 0.12, 0.05))
	shrub(s, vec{-6.2, 0.4, 1.1}, vec{0.6, 0.5, 0.55}, rgb(0.06, 0.12, 0.04))
	s.tree(-5.0, 6.5, 3.4, 1.4, 1)
	s.box(vec{-40, 0, 10.6}, vec{40, 0.03, 12.6}, pavers(gray(0.5), 0.3, 0.3, 0.01, 0.2, true))
	s.box(vec{-40, 0, 12.6}, vec{40, 0.12, 12.75}, concrete(gray(0.55)))
	s.box(vec{-40, 0, 12.75}, vec{40, 0.01, 19}, asphalt)
	s.house(-24, -6, -12, 4, 5.4, 3.0, false, rgb(0.72, 0.68, 0.6), rgb(0.3, 0.12, 0.08), true)
	s.tree(-11, 2.5, 4.2, 1.8, 2)
	s.house(-16, 24, -4, 33, 5.8, 3.2, true, rgb(0.7, 0.66, 0.58), rgb(0.2, 0.2, 0.21), true)
	s.house(-1, 23, 10, 32, 5.6, 3.0, true, rgb(0.62, 0.6, 0.58), rgb(0.32, 0.13, 0.08), true)
	s.tree(-20, 22, 5, 2.4, 3)
	s.car(5.5, 15.8, true, rgb(0.3, 0.31, 0.33))
	return s
}

func driveway(ev bool) *scene {
	s := &scene{eye: vec{-3.2, 3.1, -0.4}, look: vec{1.9, 0.2, 8.5}, hfov: 100, barrel: 0.1}
	s.outdoor(ev, vec{0.55, 0.75, -0.35})
	s.lawn()
	// house side wall on the right of the picture, with a downpipe
	s.box(vec{-14, 0, -6}, vec{-3.9, 6, 4.0}, func(p, n vec) vec {
		if p[1] < 0.4 {
			return concrete(gray(0.25))(p, n)
		}
		return plaster(rgb(0.66, 0.63, 0.58))(p, n)
	})
	s.add(cylinder{ax: 1, base: vec{-3.82, 0, 3.8}, r: 0.05, h: 5.8}, flat(gray(0.3)))
	// driveway, border stones
	s.box(vec{-3.9, 0, -2}, vec{3.0, 0.03, 13}, pavers(rgb(0.4, 0.38, 0.36), 0.2, 0.1, 0.006, 0.3, false))
	s.box(vec{3.0, 0, -2}, vec{3.12, 0.06, 13}, concrete(gray(0.5)))
	s.car(0.35, 5.8, false, rgb(0.07, 0.12, 0.2))
	// bins at the street end of the hedge
	for i, c := range []vec{gray(0.08), rgb(0.04, 0.14, 0.07)} {
		z := 11.0 + float64(i)*0.75
		s.box(vec{-4.15, 0, z}, vec{-3.5, 1.0, z + 0.65}, flat(c))
		s.box(vec{-4.18, 1.0, z - 0.03}, vec{-3.45, 1.06, z + 0.68}, flat(c.mul(0.8)))
	}
	// hedge beyond the house, lawn with a tree and shrubs
	s.hedge(vec{-5.2, 0, 4.1}, vec{-4.2, 1.7, 13})
	s.tree(6.0, 7.5, 3.2, 1.4, 4)
	shrub(s, vec{4.2, 0.4, 2.0}, vec{0.6, 0.45, 0.6}, rgb(0.09, 0.13, 0.05))
	shrub(s, vec{5.0, 0.35, 2.6}, vec{0.5, 0.4, 0.5}, rgb(0.07, 0.12, 0.05))
	s.hedge(vec{8.5, 0, -2}, vec{9.3, 1.6, 13})
	// street with a lamp post
	s.box(vec{-40, 0, 13}, vec{40, 0.1, 15}, pavers(gray(0.48), 0.3, 0.3, 0.01, 0.2, true))
	s.box(vec{-40, 0, 15}, vec{40, 0.1, 15.15}, concrete(gray(0.58)))
	s.box(vec{-40, 0, 15.15}, vec{40, 0.01, 22}, func(p, n vec) vec {
		if math.Abs(p[2]-18.6) < 0.06 && math.Mod(p[0]+100, 6) < 3 {
			return gray(0.7)
		}
		return asphalt(p, n)
	})
	s.box(vec{-40, 0, 22}, vec{40, 0.1, 24}, pavers(gray(0.48), 0.3, 0.3, 0.01, 0.2, true))
	s.add(cylinder{ax: 1, base: vec{4.5, 0.1, 14.6}, r: 0.06, h: 4.6}, flat(gray(0.3)))
	s.box(vec{4.3, 4.6, 14.4}, vec{4.7, 4.75, 15.2}, flat(gray(0.25)))
	s.hedge(vec{-30, 0, 24.5}, vec{-4, 1.3, 25.3})
	s.hedge(vec{-1, 0, 24.5}, vec{30, 1.3, 25.3})
	s.house(-20, 30, -6, 39, 5.6, 3.2, true, rgb(0.68, 0.64, 0.56), rgb(0.3, 0.12, 0.08), true)
	s.house(-2, 31, 11, 40, 5.4, 3.0, true, rgb(0.7, 0.7, 0.68), rgb(0.18, 0.18, 0.19), true)
	s.house(15, 29, 28, 38, 5.8, 3.4, true, rgb(0.64, 0.6, 0.55), rgb(0.28, 0.12, 0.08), true)
	s.tree(-3, 27, 5, 2.2, 5)
	s.tree(13, 27.5, 5.5, 2.5, 6)
	s.car(-6, 20.3, true, rgb(0.55, 0.56, 0.57))
	return s
}

func garden(ev bool) *scene {
	s := &scene{eye: vec{-1.2, 2.9, 0}, look: vec{0.9, 0.3, 9}, hfov: 100, barrel: 0.1}
	s.outdoor(ev, vec{0.5, 0.8, 0.45})
	s.lawn()
	s.box(vec{-7, 0, -1}, vec{7, 0.04, 3.6}, slabs(gray(0.5), 0.6, 0.012))
	// fence: back and sides, with posts
	fence := planks(rgb(0.3, 0.2, 0.12), hor, func(p vec) float64 { return p[1] }, 0.12, 0.012, 0)
	s.box(vec{-7, 0, 16}, vec{7, 1.8, 16.05}, fence)
	s.box(vec{-7.05, 0, 0}, vec{-7, 1.8, 16}, fence)
	s.box(vec{7, 0, 0}, vec{7.05, 1.8, 16}, fence)
	for x := -7.0; x <= 7; x += 2 {
		s.box(vec{x - 0.05, 0, 15.9}, vec{x + 0.05, 1.85, 16}, flat(rgb(0.22, 0.15, 0.09)))
	}
	// shed with horizontal cladding and a mono-pitch roof
	clad := planks(rgb(0.36, 0.26, 0.16), func(p vec) float64 { return p[1] }, hor, 0.14, 0.01, 0)
	s.box(vec{3.2, 0, 11.6}, vec{6.2, 2.1, 15.2}, clad)
	s.box(vec{4.1, 0.05, 11.55}, vec{5.0, 1.85, 11.6}, planks(rgb(0.25, 0.18, 0.11), func(p vec) float64 { return p[0] }, func(p vec) float64 { return p[1] }, 0.1, 0.008, 0))
	s.box(vec{4.85, 0.95, 11.5}, vec{4.9, 1.0, 11.55}, flat(gray(0.05)))
	s.box(vec{3.6, 1.2, 11.55}, vec{3.95, 1.6, 11.6}, flat(gray(0.04))).gloss = 0.3
	s.add(prism([][2]float64{{11.3, 2.25}, {15.5, 2.0}, {15.5, 2.1}, {11.3, 2.38}}, 3.0, 6.4, func(a, b, w float64) vec { return vec{w, b, a} }), concrete(gray(0.12)))
	s.box(vec{3.2, 2.0, 11.6}, vec{6.2, 2.25, 11.65}, clad)
	// tree, flower bed
	s.tree(-4.3, 12.6, 3.6, 1.7, 7)
	s.box(vec{-7, 0, 14.8}, vec{3.1, 0.06, 15.95}, concrete(rgb(0.13, 0.09, 0.06)))
	for i, x := range []float64{-6.2, -2.6, -1.4, -0.3, 0.9, 2.2} {
		base := []vec{rgb(0.07, 0.13, 0.05), rgb(0.09, 0.14, 0.04), rgb(0.06, 0.11, 0.05)}[i%3]
		r := 0.45 + 0.2*hash01(int64(i), 2, 2)
		bloom := []vec{rgb(0.55, 0.12, 0.18), rgb(0.6, 0.5, 0.1), rgb(0.5, 0.35, 0.55)}[i%3]
		o := s.add(ellipsoid{vec{x, r * 0.75, 15.4}, vec{r, r * 0.9, r * 0.8}}, func(p, n vec) vec {
			if hash01(fl(p[0]*14), fl(p[1]*14), fl(p[2]*14)) > 0.9 {
				return bloom
			}
			return foliage(base)(p, n)
		})
		o.bump, o.bumpFreq = 0.6, 9
	}
	// raised bed
	wood := planks(rgb(0.32, 0.22, 0.13), func(p vec) float64 { return p[1] }, hor, 0.13, 0.008, 0)
	s.box(vec{-3.6, 0, 5.2}, vec{-1.4, 0.4, 5.25}, wood)
	s.box(vec{-3.6, 0, 6.35}, vec{-1.4, 0.4, 6.4}, wood)
	s.box(vec{-3.6, 0, 5.2}, vec{-3.55, 0.4, 6.4}, wood)
	s.box(vec{-1.45, 0, 5.2}, vec{-1.4, 0.4, 6.4}, wood)
	s.box(vec{-3.55, 0, 5.25}, vec{-1.45, 0.34, 6.35}, concrete(rgb(0.12, 0.08, 0.05)))
	for i := 0; i < 6; i++ {
		shrub(s, vec{-3.2 + float64(i%3)*0.7, 0.42, 5.55 + float64(i/3)*0.5}, vec{0.2, 0.12, 0.2}, rgb(0.14, 0.24, 0.07))
	}
	// stepping stones to the shed
	for i := 0; i < 6; i++ {
		s.add(cylinder{ax: 1, base: vec{1.4 + float64(i)*0.55, 0, 4.4 + float64(i)*1.2}, r: 0.27, h: 0.025}, concrete(gray(0.5)))
	}
	// patio table and two chairs
	teak := planks(rgb(0.36, 0.24, 0.14), func(p vec) float64 { return p[2] }, func(p vec) float64 { return p[0] }, 0.09, 0.006, 0)
	s.box(vec{0.3, 0.72, 1.4}, vec{1.6, 0.76, 2.3}, teak)
	for _, c := range [][2]float64{{0.36, 1.46}, {1.5, 1.46}, {0.36, 2.2}, {1.5, 2.2}} {
		s.box(vec{c[0], 0.04, c[1]}, vec{c[0] + 0.05, 0.72, c[1] + 0.05}, flat(rgb(0.3, 0.2, 0.12)))
	}
	for _, z := range []float64{2.55, 0.7} {
		back := z + 0.45
		if z < 1 {
			back = z
		}
		s.box(vec{0.6, 0.44, z}, vec{1.1, 0.47, z + 0.48}, teak)
		s.box(vec{0.6, 0.47, back}, vec{1.1, 0.95, back + 0.04}, teak)
		for _, c := range [][2]float64{{0.62, z + 0.02}, {1.04, z + 0.02}, {0.62, z + 0.42}, {1.04, z + 0.42}} {
			s.box(vec{c[0], 0.04, c[1]}, vec{c[0] + 0.04, 0.44, c[1] + 0.04}, flat(rgb(0.3, 0.2, 0.12)))
		}
	}
	// beyond the fence: neighbours' roofs and a tree line
	s.house(-14, 22, -3, 31, 5.4, 3.4, true, rgb(0.7, 0.66, 0.6), rgb(0.3, 0.12, 0.08), true)
	s.house(1, 21, 12, 30, 5.6, 3.2, true, rgb(0.66, 0.64, 0.6), rgb(0.2, 0.2, 0.21), true)
	for i := int64(0); i < 9; i++ {
		x := -16 + float64(i)*4 + hash01(i, 0, 9)*2
		s.tree(x, 18.5+hash01(i, 1, 9)*3, 4+hash01(i, 2, 9)*3, 1.8+hash01(i, 3, 9), 10+i)
	}
	return s
}
