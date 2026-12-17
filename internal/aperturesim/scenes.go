package aperturesim

// The five invented demo scenes. Units are metres, y is up. Nothing here
// depicts a real place, and no scene contains people.

import "math"

func sceneDefs() map[string]sceneDef {
	day := grade{exposure: 1, saturation: 0.82, tint: vec{0.98, 1, 1.02}, contrast: 1.06, grain: 6, vignette: 0.3}
	eve := grade{exposure: 1.15, saturation: 0.78, tint: vec{1.04, 0.99, 0.93}, contrast: 1.04, grain: 8, vignette: 0.35}
	return map[string]sceneDef{
		CamFrontDoor: {build: frontDoor, look: day, lookEv: eve, clock: "14:32:07", clkEv: "15:51:26"},
		CamDriveway:  {build: driveway, look: day, lookEv: eve, clock: "14:32:09", clkEv: "15:47:03"},
		CamGarden:    {build: garden, look: day, lookEv: eve, clock: "14:32:08", clkEv: "15:39:58"},
		CamGarage: {build: garage,
			look:   grade{exposure: 1.05, saturation: 0.7, tint: vec{0.96, 1.02, 0.97}, contrast: 1.04, grain: 8, vignette: 0.35},
			lookEv: grade{exposure: 1.1, saturation: 0.65, tint: vec{0.97, 1.02, 0.96}, contrast: 1.02, grain: 11, vignette: 0.4},
			clock:  "14:32:06", clkEv: "18:05:41"},
		CamHallway: {build: hallway,
			look:   grade{exposure: 1, mono: true, contrast: 1.08, tint: vec{1, 1, 1}, grain: 10, vignette: 0.45},
			lookEv: grade{exposure: 1.1, saturation: 0.8, tint: vec{1.02, 1, 0.96}, contrast: 1.03, grain: 9, vignette: 0.35},
			clock:  "02:14:37", clkEv: "19:22:15"},
	}
}

// ---- materials ----------------------------------------------------------------

func fl(x float64) int64 { return int64(math.Floor(x)) }

func grass(p, n vec) vec {
	big := fbm(vec{p[0] * 0.22, 0.3, p[2] * 0.22}, 3)
	mid := fbm(vec{p[0] * 2.5, 1.7, p[2] * 2.5}, 3)
	fine := hash01(fl(p[0]*70), fl(p[2]*70), 3)
	c := mix(rgb(0.075, 0.14, 0.04), rgb(0.16, 0.19, 0.07), smooth(0.4, 0.75, big))
	return c.mul(0.7 + 0.6*mid).mul(0.7 + 0.6*fine)
}

func foliage(base vec) albedo {
	return func(p, n vec) vec {
		f := fbm(p.mul(5), 3)
		g := hash01(fl(p[0]*35), fl(p[1]*35), fl(p[2]*35))
		return base.mul(0.4 + 1.2*f).mul(0.65 + 0.7*g)
	}
}

// hor is the horizontal coordinate along an axis-aligned wall.
func hor(p vec) float64 { return p[0] + p[2] }

func plaster(base vec) albedo {
	return func(p, n vec) vec {
		c := base.mul(0.93 + 0.1*fbm(p.mul(2.5), 3))
		c = c.mul(0.97 + 0.03*hash01(fl(hor(p)*200), fl(p[1]*200), 5))
		return c.mul(0.86 + 0.14*smooth(0, 0.7, p[1])) // splash dirt at the bottom
	}
}

// pavers is a running-bond pattern in the ground plane.
func pavers(base vec, w, h, joint, vari float64, alongX bool) albedo {
	return func(p, n vec) vec {
		a, b := p[0], p[2]
		if !alongX {
			a, b = b, a
		}
		u, v := a/w, b/h
		row := math.Floor(v)
		if int64(row)%2 != 0 {
			u += 0.5
		}
		col := math.Floor(u)
		fu, fv := u-col, v-row
		hs := hash01(int64(col), int64(row), 11)
		c := base.mul(1 - vari/2 + vari*hs).mul(0.85 + 0.3*fbm(p.mul(5), 2))
		ju, jv := joint/w, joint/h
		if fu < ju || fv < jv {
			return c.mul(0.35)
		}
		e := math.Min(math.Min(fu-ju, 1-fu), math.Min(fv-jv, 1-fv))
		return c.mul(0.8 + 0.2*smooth(0, 0.08, e))
	}
}

func slabs(base vec, size, joint float64) albedo {
	return func(p, n vec) vec {
		u, v := p[0]/size, p[2]/size
		fu, fv := u-math.Floor(u), v-math.Floor(v)
		hs := hash01(fl(u), fl(v), 21)
		c := base.mul(0.9 + 0.2*hs).mul(0.8 + 0.35*fbm(p.mul(3), 3))
		c = c.mul(0.85 + 0.3*hash01(fl(p[0]*120), fl(p[2]*120), 2))
		if fu < joint/size || fv < joint/size {
			return c.mul(0.4)
		}
		return c
	}
}

func asphalt(p, n vec) vec {
	c := gray(0.085).mul(0.8 + 0.4*fbm(p.mul(0.7), 3))
	return c.mul(0.7 + 0.6*hash01(fl(p[0]*90), fl(p[2]*90), 4))
}

func concrete(base vec) albedo {
	return func(p, n vec) vec {
		c := base.mul(0.82 + 0.3*fbm(p.mul(1.3), 4))
		return c.mul(0.9 + 0.2*hash01(fl(p[0]*80), fl(p[1]*80+p[2]*80), 6))
	}
}

// planks: boards across coordinate `across` (width w), running along
// `along`; seams every seg metres along the board when seg > 0.
func planks(base vec, across, along func(vec) float64, w, gap, seg float64) albedo {
	return func(p, n vec) vec {
		a := across(p) / w
		i := math.Floor(a)
		l := along(p)
		j := int64(0)
		if seg > 0 {
			off := hash01(int64(i), 0, 41) * seg
			j = fl((l + off) / seg)
			if f := (l + off) / seg; f-math.Floor(f) < 0.006/seg {
				return base.mul(0.3)
			}
		}
		hs := hash01(int64(i), j, 31)
		grain := vnoise(l*1.5, a*9+hs*50, 0)
		c := base.mul(0.78 + 0.4*hs).mul(0.82 + 0.3*grain)
		if a-i < gap/w {
			return c.mul(0.3)
		}
		return c
	}
}

func brick(p, n vec) vec {
	u, v := hor(p)/0.24, p[1]/0.075
	row := math.Floor(v)
	if int64(row)%2 != 0 {
		u += 0.5
	}
	col := math.Floor(u)
	hs := hash01(int64(col), int64(row), 51)
	c := mix(rgb(0.36, 0.14, 0.08), rgb(0.5, 0.25, 0.14), hs).mul(0.85 + 0.25*fbm(p.mul(9), 2))
	if u-col < 0.05 || v-row < 0.15 {
		return gray(0.42).mul(0.9 + 0.2*hs)
	}
	return c
}

func sky(zenith, horizon vec, clouds float64) func(d vec) vec {
	return func(d vec) vec {
		y := math.Max(d[1], 0)
		c := mix(horizon, zenith, math.Pow(y, 0.55))
		if clouds > 0 && d[1] > 0.01 {
			k := 1.4 / (d[1] + 0.12)
			cl := smooth(0.42, 0.78, fbm(vec{d[0] * k, 0.5, d[2] * k}, 5))
			c = mix(c, horizon.mul(1.08), cl*clouds)
		}
		return c
	}
}

// outdoor sets sun and sky; evening = the event-thumbnail light.
func (s *scene) outdoor(evening bool, sunDir vec) {
	s.aoRays, s.aoDist, s.aoAmount = 2, 0.6, 0.7
	s.sunSoft = 0.05
	if evening {
		s.sunDir = vec{sunDir[0] * 1.6, 0.32, sunDir[2] * 1.2}.norm()
		s.sunCol = rgb(1.5, 0.95, 0.55)
		s.skyAmb, s.gndAmb = rgb(0.34, 0.38, 0.5), rgb(0.16, 0.14, 0.1)
		s.sky = sky(rgb(0.45, 0.6, 0.95), rgb(1.6, 1.25, 0.95), 0.5)
		s.hazeCol = rgb(1.0, 0.85, 0.7)
	} else {
		s.sunDir = sunDir.norm()
		s.sunCol = rgb(2.1, 1.95, 1.72)
		s.skyAmb, s.gndAmb = rgb(0.5, 0.6, 0.78), rgb(0.22, 0.22, 0.17)
		s.sky = sky(rgb(0.65, 0.9, 1.45), rgb(1.6, 1.68, 1.75), 0.55)
		s.hazeCol = rgb(1.15, 1.22, 1.3)
	}
	s.haze = 0.0035
}

func mn(a, b vec) vec { return vec{math.Min(a[0], b[0]), math.Min(a[1], b[1]), math.Min(a[2], b[2])} }
func mx(a, b vec) vec { return vec{math.Max(a[0], b[0]), math.Max(a[1], b[1]), math.Max(a[2], b[2])} }

func blocks(base vec) albedo {
	return func(p, n vec) vec {
		u, v := hor(p)/0.4, p[1]/0.2
		if int64(math.Floor(v))%2 != 0 {
			u += 0.5
		}
		hs := hash01(fl(u), fl(v), 71)
		c := base.mul(0.95 + 0.08*hs).mul(0.9 + 0.12*fbm(p.mul(2), 3))
		if u-math.Floor(u) < 0.025 || v-math.Floor(v) < 0.05 {
			return c.mul(0.78)
		}
		return c
	}
}

func garage(ev bool) *scene {
	s := &scene{eye: vec{0.9, 2.45, 0.2}, look: vec{-0.5, 0.55, 5.4}, hfov: 102, barrel: 0.11}
	s.aoRays, s.aoDist, s.aoAmount = 3, 0.5, 0.55
	s.ambient = gray(0.06)
	floor := func(p, n vec) vec {
		c := concrete(gray(0.46))(p, n)
		stain := smooth(0.66, 0.74, fbm(vec{p[0] * 2.2, 3, p[2] * 2.2}, 4)) * smooth(2.2, 0.6, math.Hypot(p[0]+0.3, p[2]-3.4))
		c = c.mul(1 - 0.45*stain)
		if math.Abs(math.Mod(p[2]+30, 3.2)) < 0.012 {
			c = c.mul(0.5)
		}
		return c
	}
	s.add(plane{0}, floor)
	wall := blocks(rgb(0.7, 0.7, 0.68))
	s.box(vec{-3.2, 0, -0.3}, vec{-3, 2.9, 6.8}, wall)
	s.box(vec{3, 0, -0.3}, vec{3.2, 2.9, 6.8}, wall)
	s.box(vec{-3.2, 0, -0.3}, vec{3.2, 2.9, -0.1}, wall)
	s.box(vec{-3.2, 2.7, -0.3}, vec{3.2, 2.9, 6.8}, concrete(gray(0.6)))
	s.box(vec{-3.2, 0, 6.5}, vec{3.2, 2.9, 6.8}, wall)
	// roller door with slats and side rails
	s.box(vec{-2.5, 0, 6.42}, vec{2.5, 2.3, 6.5}, func(p, n vec) vec {
		f := math.Mod(p[1], 0.11) / 0.11
		c := gray(0.72).mul(0.94 + 0.06*fbm(p.mul(2), 2))
		if f < 0.12 {
			return c.mul(0.55)
		}
		return c.mul(0.9 + 0.1*f)
	})
	s.box(vec{-2.62, 0, 6.3}, vec{-2.5, 2.4, 6.5}, flat(gray(0.35)))
	s.box(vec{2.5, 0, 6.3}, vec{2.62, 2.4, 6.5}, flat(gray(0.35)))
	s.box(vec{-2.7, 2.3, 6.1}, vec{2.7, 2.65, 6.5}, flat(gray(0.4)))
	// left shelving with bins and cans
	metal := flat(gray(0.38))
	for _, z := range []float64{2.6, 3.9, 5.2} {
		s.box(vec{-3.0, 0, z}, vec{-2.96, 2.0, z + 0.04}, metal)
		s.box(vec{-2.54, 0, z}, vec{-2.5, 2.0, z + 0.04}, metal)
	}
	bins := []vec{rgb(0.1, 0.18, 0.4), gray(0.25), rgb(0.6, 0.55, 0.45), rgb(0.1, 0.3, 0.15), gray(0.6)}
	for k, y := range []float64{0.06, 0.62, 1.22, 1.82} {
		s.box(vec{-3.0, y, 2.6}, vec{-2.5, y + 0.03, 5.24}, metal)
		if y > 1.8 {
			continue
		}
		for i := 0; i < 5; i++ {
			z := 2.68 + float64(i)*0.5
			if hash01(int64(i), int64(k), 81) < 0.2 {
				continue
			}
			hgt := 0.28 + 0.2*hash01(int64(i), int64(k), 82)
			c := bins[(i+k)%len(bins)]
			if hash01(int64(i), int64(k), 83) < 0.3 {
				s.add(cylinder{ax: 1, base: vec{-2.75, y + 0.03, z + 0.2}, r: 0.11, h: 0.2}, flat(gray(0.5))).gloss = 0.2
				s.add(cylinder{ax: 1, base: vec{-2.75, y + 0.03, z + 0.2}, r: 0.112, h: 0.12}, flat(c))
				continue
			}
			s.box(vec{-2.98, y + 0.03, z}, vec{-2.56, y + 0.03 + hgt, z + 0.42}, flat(c))
		}
	}
	// workbench, pegboard and tools on the right wall
	s.box(vec{2.3, 0.86, 2.0}, vec{3.0, 0.92, 4.4}, planks(rgb(0.42, 0.3, 0.18), func(p vec) float64 { return p[0] }, func(p vec) float64 { return p[2] }, 0.1, 0.004, 0))
	for _, c := range [][2]float64{{2.33, 2.04}, {2.9, 2.04}, {2.33, 4.3}, {2.9, 4.3}} {
		s.box(vec{c[0], 0, c[1]}, vec{c[0] + 0.06, 0.86, c[1] + 0.06}, flat(gray(0.2)))
	}
	s.box(vec{2.35, 0.25, 2.06}, vec{2.97, 0.28, 4.36}, planks(rgb(0.4, 0.3, 0.2), func(p vec) float64 { return p[0] }, func(p vec) float64 { return p[2] }, 0.1, 0.004, 0))
	s.box(vec{2.98, 1.05, 2.0}, vec{3.0, 1.95, 4.4}, func(p, n vec) vec {
		u, v := math.Mod(p[2], 0.025)/0.025, math.Mod(p[1], 0.025)/0.025
		if math.Hypot(u-0.5, v-0.5) < 0.18 {
			return gray(0.04)
		}
		return rgb(0.45, 0.34, 0.22)
	})
	for i := 0; i < 9; i++ {
		z := 2.15 + float64(i)*0.24
		l := 0.15 + 0.25*hash01(int64(i), 0, 91)
		c := []vec{rgb(0.45, 0.05, 0.03), gray(0.08), gray(0.45), rgb(0.5, 0.35, 0.03)}[i%4]
		s.box(vec{2.94, 1.75 - l, z}, vec{2.98, 1.75, z + 0.035 + 0.04*float64(i%2)}, flat(c))
	}
	s.box(vec{2.45, 0.92, 2.3}, vec{2.75, 1.08, 2.5}, flat(gray(0.15)))
	s.box(vec{2.4, 0, 3.2}, vec{2.95, 0.5, 3.8}, flat(rgb(0.45, 0.04, 0.03))).gloss = 0.08
	s.box(vec{2.4, 0.5, 3.2}, vec{2.95, 0.53, 3.8}, flat(gray(0.1)))
	// cardboard boxes and a mower on the floor
	cb := func(p, n vec) vec {
		c := rgb(0.5, 0.36, 0.2).mul(0.9 + 0.15*fbm(p.mul(4), 2))
		if math.Abs(n[1]) > 0.5 && math.Abs(math.Mod(p[0]+10, 0.5)-0.25) < 0.025 {
			return rgb(0.62, 0.5, 0.32)
		}
		return c
	}
	s.box(vec{-1.9, 0, 5.4}, vec{-1.3, 0.45, 6.0}, cb)
	s.box(vec{-1.25, 0, 5.6}, vec{-0.75, 0.38, 6.1}, cb)
	s.box(vec{-1.8, 0.45, 5.5}, vec{-1.35, 0.78, 5.95}, cb)
	s.box(vec{0.6, 0.12, 4.9}, vec{1.15, 0.42, 5.6}, flat(rgb(0.1, 0.35, 0.12))).gloss = 0.1
	for _, w := range [][2]float64{{0.6, 5.0}, {0.6, 5.5}, {1.13, 5.0}, {1.13, 5.5}} {
		s.add(cylinder{ax: 0, base: vec{w[0] - 0.02, 0.1, w[1]}, r: 0.1, h: 0.04}, flat(gray(0.04)))
	}
	// ceiling tubes
	tube := gray(1.8)
	zs := [][2]float64{{1.2, 2.6}, {3.6, 5.0}}
	for i, z := range zs {
		if ev && i == 1 {
			s.box(vec{-0.06, 2.62, z[0]}, vec{0.06, 2.7, z[1]}, flat(gray(0.55)))
			continue
		}
		o := s.box(vec{-0.06, 2.62, z[0]}, vec{0.06, 2.7, z[1]}, nil)
		o.emit, o.shadow = tube, false
		s.lights = append(s.lights, light{pos: vec{0, 2.58, (z[0] + z[1]) / 2}, col: rgb(2.9, 3.1, 2.8), size: vec{0.1, 0, 1.3}, down: true})
	}
	// light bouncing off the floor onto the ceiling and walls
	s.lights = append(s.lights, light{pos: vec{0, -0.4, 3.2}, col: rgb(2.2, 2.3, 2.2), fill: true})
	if ev {
		s.lights[0].col = s.lights[0].col.mul(0.8)
		s.lights[1].col = s.lights[1].col.mul(0.5)
		s.ambient = gray(0.04)
	}
	return s
}

func hallway(ev bool) *scene {
	s := &scene{eye: vec{0.15, 2.35, 0.1}, look: vec{-0.05, 0.7, 6.0}, hfov: 96, barrel: 0.1}
	s.aoRays, s.aoDist, s.aoAmount = 3, 0.45, 0.8
	floor := planks(rgb(0.42, 0.3, 0.19), func(p vec) float64 { return p[0] }, func(p vec) float64 { return p[2] }, 0.19, 0.004, 1.3)
	s.add(plane{0}, floor)
	wall := plaster(rgb(0.78, 0.76, 0.72))
	s.box(vec{-1.2, 0, -0.5}, vec{-0.8, 2.6, 8.5}, wall)
	s.box(vec{0.8, 0, -0.5}, vec{1.2, 2.6, 8.5}, wall)
	s.box(vec{-1.2, 2.5, -0.5}, vec{1.2, 2.7, 8.5}, plaster(gray(0.8)))
	s.box(vec{-1.2, 0, -0.5}, vec{1.2, 2.6, -0.3}, wall)
	s.box(vec{-1.2, 0, 8.0}, vec{1.2, 2.6, 8.5}, wall)
	white := flat(gray(0.82))
	s.box(vec{-0.8, 0, -0.3}, vec{-0.785, 0.09, 8}, white)
	s.box(vec{0.785, 0, -0.3}, vec{0.8, 0.09, 8}, white)
	door := func(x0, x1, z0, z1 float64, side float64) {
		// frame proud of the wall, leaf with two raised panels, handle
		s.box(vec{x0, 0, z0 - 0.07}, vec{x1, 2.12, z1 + 0.07}, white)
		lx := x0 + 0.01
		if side > 0 {
			lx = x1 - 0.02
		}
		s.box(vec{math.Min(lx, lx+0.01), 0.01, z0}, vec{math.Max(lx, lx+0.01) + 0.01, 2.04, z1}, func(p, n vec) vec {
			c := gray(0.78)
			for _, py := range [][2]float64{{0.2, 0.95}, {1.15, 1.85}} {
				if p[1] > py[0] && p[1] < py[1] && p[2] > z0+0.12 && p[2] < z1-0.12 {
					e := math.Min(math.Min(p[1]-py[0], py[1]-p[1]), math.Min(p[2]-z0-0.12, z1-0.12-p[2]))
					if e < 0.02 {
						return c.mul(0.75)
					}
				}
			}
			return c
		})
		hx := x0 + 0.04
		if side > 0 {
			hx = x1 - 0.1
		}
		s.box(vec{hx, 1.0, z1 - 0.16}, vec{hx + 0.06, 1.03, z1 - 0.08}, flat(gray(0.5))).gloss = 0.4
	}
	door(-0.8, -0.75, 2.0, 2.85, -1)
	door(0.75, 0.8, 4.4, 5.25, 1)
	door(-0.8, -0.75, 5.9, 6.75, -1)
	// front door at the end with a glass side panel
	s.box(vec{-0.45, 0, 7.92}, vec{0.45, 2.15, 8.0}, flat(gray(0.15)))
	s.box(vec{-0.38, 0.02, 7.88}, vec{0.38, 2.08, 7.92}, planks(rgb(0.3, 0.2, 0.12), func(p vec) float64 { return p[0] }, func(p vec) float64 { return p[1] }, 0.12, 0.004, 0))
	s.box(vec{0.5, 0.3, 7.95}, vec{0.72, 2.05, 8.0}, flat(gray(0.05))).gloss = 0.3
	// runner rug
	s.box(vec{-0.42, 0, 0.8}, vec{0.42, 0.012, 6.8}, func(p, n vec) vec {
		c := rgb(0.35, 0.1, 0.08)
		if math.Abs(p[0]) > 0.34 || p[2] < 0.88 || p[2] > 6.72 {
			c = rgb(0.6, 0.5, 0.35)
		} else if math.Mod(p[2]+0.05*math.Sin(p[0]*20), 0.3) < 0.04 {
			c = rgb(0.2, 0.15, 0.3)
		}
		return c.mul(0.75 + 0.5*hash01(fl(p[0]*150), fl(p[2]*150), 1))
	})
	// console table, vase, picture, coat hooks, shoes
	s.box(vec{0.42, 0.8, 1.9}, vec{0.8, 0.84, 3.1}, planks(rgb(0.3, 0.2, 0.12), func(p vec) float64 { return p[0] }, func(p vec) float64 { return p[2] }, 0.12, 0.003, 0))
	for _, c := range [][2]float64{{0.44, 1.92}, {0.44, 3.04}} {
		s.box(vec{c[0], 0, c[1]}, vec{c[0] + 0.04, 0.8, c[1] + 0.04}, flat(gray(0.1)))
	}
	s.add(cylinder{ax: 1, base: vec{0.6, 0.84, 2.2}, r: 0.08, h: 0.32}, flat(rgb(0.55, 0.58, 0.6))).gloss = 0.25
	s.add(ellipsoid{vec{0.62, 0.95, 2.8}, vec{0.12, 0.11, 0.12}}, flat(rgb(0.7, 0.66, 0.6)))
	s.box(vec{0.77, 1.3, 2.05}, vec{0.8, 1.85, 2.95}, flat(gray(0.08)))
	s.box(vec{0.765, 1.34, 2.09}, vec{0.77, 1.81, 2.91}, func(p, n vec) vec {
		return mix(rgb(0.2, 0.35, 0.5), rgb(0.85, 0.75, 0.55), smooth(0.3, 0.7, fbm(vec{p[2] * 2, p[1] * 2, 0}, 4)))
	})
	s.box(vec{-0.8, 1.6, 3.4}, vec{-0.76, 1.7, 4.6}, flat(gray(0.25)))
	for i := 0; i < 4; i++ {
		s.box(vec{-0.76, 0.0, 3.5 + float64(i)*0.28}, vec{-0.5, 0.11, 3.62 + float64(i)*0.28}, flat(gray(0.08+0.1*float64(i%2))))
	}
	// ceiling lamp
	s.add(ellipsoid{vec{0, 2.5, 3.2}, vec{0.22, 0.07, 0.22}}, flat(gray(0.9)))
	if ev {
		s.ambient = gray(0.06)
		s.lights = []light{
			{pos: vec{0, 2.38, 3.2}, col: rgb(2.6, 2.2, 1.6), size: vec{0.3, 0, 0.3}, down: true},
			{pos: vec{0, 2.38, 6.4}, col: rgb(1.8, 1.5, 1.1), size: vec{0.3, 0, 0.3}, down: true},
		}
	} else {
		s.ambient = gray(0.004)
		s.irLamp = 5.5
	}
	return s
}
