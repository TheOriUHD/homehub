package aperturesim

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"strings"
	"sync"
	"time"
)

// Still sizes: snapshots and recorded frames are 720p like a substream
// grab; event thumbnails are smaller.
const (
	StillW, StillH = 1280, 720
	ThumbW, ThumbH = 480, 270
)

// grade is the per-camera look of the post pass.
type grade struct {
	exposure   float64
	saturation float64
	tint       vec // multiplied after tone mapping
	contrast   float64
	mono       bool    // IR night mode
	grain      float64 // noise amplitude in 8-bit steps
	vignette   float64
}

// sceneDef is one camera's picture: the scene builder (variant = the
// event-thumbnail time of day), the look, and the OSD clock time.
type sceneDef struct {
	build        func(variant bool) *scene
	look, lookEv grade
	clock, clkEv string // HH:MM:SS burned into the OSD
}

type stillSet struct {
	still, thumb []byte
}

var (
	stillsOnce sync.Once
	stills     map[string]stillSet
)

// Prerender renders every camera's stills now (normally lazily on first
// use). The demo calls it at startup so the first screenshot is instant.
func Prerender() { stillsOnce.Do(renderAll) }

func renderAll() {
	stills = map[string]stillSet{}
	date := time.Now()
	var mu sync.Mutex
	var wg sync.WaitGroup
	for id, def := range sceneDefs() {
		name := cameraNames[id]
		wg.Add(1)
		go func() {
			defer wg.Done()
			st := renderStill(def, false, name, date, StillW, StillH)
			th := renderStill(def, true, name, date, ThumbW, ThumbH)
			mu.Lock()
			stills[id] = stillSet{still: st, thumb: th}
			mu.Unlock()
		}()
	}
	wg.Wait()
}

// stillFor is the cached 1280x720 JPEG for a camera (snapshot + frame).
func stillFor(cameraID string) []byte {
	Prerender()
	if s, ok := stills[cameraID]; ok {
		return s.still
	}
	return stills[CamFrontDoor].still
}

// thumbFor is the cached event thumbnail for a camera.
func thumbFor(cameraID string) []byte {
	Prerender()
	if s, ok := stills[cameraID]; ok {
		return s.thumb
	}
	return stills[CamFrontDoor].thumb
}

// renderScale is the trace resolution relative to the output: the
// upscale is part of the soft CCTV look and keeps startup fast.
const renderScale = 0.7

func renderStill(def sceneDef, variant bool, name string, date time.Time, w, h int) []byte {
	sc := def.build(variant)
	g, clock := def.look, def.clock
	if variant {
		g, clock = def.lookEv, def.clkEv
	}
	rw, rh := int(float64(w)*renderScale), int(float64(h)*renderScale)
	if w <= ThumbW {
		// small enough to trace at full size; a downscaled grab also
		// shows less grain
		rw, rh = w, h
		g.grain *= 0.5
	}
	seed := hashi(int64(len(name)), int64(w), 7)
	lin := sc.render(rw, rh, seed)
	img := post(lin, rw, rh, w, h, g, seed)
	stamp := date.Format("2006-01-02") + " " + strings.ToUpper(date.Format("Mon")) + " " + clock
	scale := max(1, h/240)
	drawText(img, 8*scale, 8*scale, stamp, scale)
	label := strings.ToUpper(name)
	drawText(img, w-textWidth(label, scale)-8*scale, h-7*scale-8*scale, label, scale)
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 78})
	return buf.Bytes()
}

const toneLUTScale = 1024

// toneCurve maps linear light (x toneLUTScale) through a soft shoulder
// and display gamma.
var toneCurve = sync.OnceValue(func() []float64 {
	out := make([]float64, 12*toneLUTScale)
	for i := range out {
		x := 1 - math.Exp(-float64(i)/toneLUTScale*1.1)
		out[i] = math.Pow(x, 1/2.2)
	}
	return out
})

func post(lin []vec, rw, rh, w, h int, g grade, seed uint64) *image.RGBA {
	// tone map + grade at trace resolution
	tm := make([]vec, len(lin))
	curve := toneCurve()
	for i, c := range lin {
		c = c.mul(g.exposure * toneLUTScale)
		for k := 0; k < 3; k++ {
			c[k] = curve[min(max(int(c[k]), 0), len(curve)-1)]
		}
		l := 0.299*c[0] + 0.587*c[1] + 0.114*c[2]
		if g.mono {
			c = gray(l)
		} else {
			c = mix(gray(l), c, g.saturation)
		}
		c = c.had(g.tint)
		for k := 0; k < 3; k++ {
			c[k] = clamp01(0.5 + (c[k]-0.5)*g.contrast)
		}
		tm[i] = c
	}
	// soften: 3x3 blur blended with the original (optics + noise cleanup)
	soft := make([]vec, len(tm))
	for y := 0; y < rh; y++ {
		for x := 0; x < rw; x++ {
			var s vec
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					xx, yy := min(max(x+dx, 0), rw-1), min(max(y+dy, 0), rh-1)
					wt := 1.0
					if dx == 0 && dy == 0 {
						wt = 4
					} else if dx == 0 || dy == 0 {
						wt = 2
					}
					s = s.add(tm[yy*rw+xx].mul(wt))
				}
			}
			soft[y*rw+x] = s.mul(1.0 / 16)
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rnd{s: seed | 1}
	for y := 0; y < h; y++ {
		fy := (float64(y)+0.5)*float64(rh)/float64(h) - 0.5
		y0 := min(max(int(math.Floor(fy)), 0), rh-1)
		y1 := min(y0+1, rh-1)
		ty := clamp01(fy - float64(y0))
		for x := 0; x < w; x++ {
			fx := (float64(x)+0.5)*float64(rw)/float64(w) - 0.5
			x0 := min(max(int(math.Floor(fx)), 0), rw-1)
			x1 := min(x0+1, rw-1)
			tx := clamp01(fx - float64(x0))
			c := mix(mix(soft[y0*rw+x0], soft[y0*rw+x1], tx), mix(soft[y1*rw+x0], soft[y1*rw+x1], tx), ty)
			// vignette
			u, v := float64(x)/float64(w)*2-1, float64(y)/float64(h)*2-1
			vr := (u*u + v*v) / 2
			c = c.mul(1 - g.vignette*vr*math.Sqrt(vr))
			// grain: luminance noise, stronger in the shadows, plus a
			// little chroma noise
			l := 0.299*c[0] + 0.587*c[1] + 0.114*c[2]
			amp := g.grain / 255 * (1.4 - 0.8*l)
			n := (r.f() + r.f() + r.f() - 1.5) * amp * 1.6
			var px [3]uint8
			for k := 0; k < 3; k++ {
				ch := n
				if !g.mono {
					ch += (r.f() - 0.5) * amp * 0.5
				}
				px[k] = uint8(clamp01(c[k]+ch)*255 + 0.5)
			}
			i := img.PixOffset(x, y)
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = px[0], px[1], px[2], 255
		}
	}
	return img
}

// ---- OSD font: 5x7 bitmap, white with a dark outline like an NVR overlay ----

var glyphs = map[rune][7]string{
	'0': {"01110", "10001", "10011", "10101", "11001", "10001", "01110"},
	'1': {"00100", "01100", "00100", "00100", "00100", "00100", "01110"},
	'2': {"01110", "10001", "00001", "00010", "00100", "01000", "11111"},
	'3': {"11111", "00010", "00100", "00010", "00001", "10001", "01110"},
	'4': {"00010", "00110", "01010", "10010", "11111", "00010", "00010"},
	'5': {"11111", "10000", "11110", "00001", "00001", "10001", "01110"},
	'6': {"00110", "01000", "10000", "11110", "10001", "10001", "01110"},
	'7': {"11111", "00001", "00010", "00100", "01000", "01000", "01000"},
	'8': {"01110", "10001", "10001", "01110", "10001", "10001", "01110"},
	'9': {"01110", "10001", "10001", "01111", "00001", "00010", "01100"},
	'A': {"01110", "10001", "10001", "11111", "10001", "10001", "10001"},
	'B': {"11110", "10001", "10001", "11110", "10001", "10001", "11110"},
	'C': {"01110", "10001", "10000", "10000", "10000", "10001", "01110"},
	'D': {"11100", "10010", "10001", "10001", "10001", "10010", "11100"},
	'E': {"11111", "10000", "10000", "11110", "10000", "10000", "11111"},
	'F': {"11111", "10000", "10000", "11110", "10000", "10000", "10000"},
	'G': {"01110", "10001", "10000", "10111", "10001", "10001", "01111"},
	'H': {"10001", "10001", "10001", "11111", "10001", "10001", "10001"},
	'I': {"01110", "00100", "00100", "00100", "00100", "00100", "01110"},
	'J': {"00111", "00010", "00010", "00010", "00010", "10010", "01100"},
	'K': {"10001", "10010", "10100", "11000", "10100", "10010", "10001"},
	'L': {"10000", "10000", "10000", "10000", "10000", "10000", "11111"},
	'M': {"10001", "11011", "10101", "10101", "10001", "10001", "10001"},
	'N': {"10001", "10001", "11001", "10101", "10011", "10001", "10001"},
	'O': {"01110", "10001", "10001", "10001", "10001", "10001", "01110"},
	'P': {"11110", "10001", "10001", "11110", "10000", "10000", "10000"},
	'Q': {"01110", "10001", "10001", "10001", "10101", "10010", "01101"},
	'R': {"11110", "10001", "10001", "11110", "10100", "10010", "10001"},
	'S': {"01111", "10000", "10000", "01110", "00001", "00001", "11110"},
	'T': {"11111", "00100", "00100", "00100", "00100", "00100", "00100"},
	'U': {"10001", "10001", "10001", "10001", "10001", "10001", "01110"},
	'V': {"10001", "10001", "10001", "10001", "10001", "01010", "00100"},
	'W': {"10001", "10001", "10001", "10101", "10101", "10101", "01010"},
	'X': {"10001", "10001", "01010", "00100", "01010", "10001", "10001"},
	'Y': {"10001", "10001", "10001", "01010", "00100", "00100", "00100"},
	'Z': {"11111", "00001", "00010", "00100", "01000", "10000", "11111"},
	'-': {"00000", "00000", "00000", "11111", "00000", "00000", "00000"},
	':': {"00000", "01100", "01100", "00000", "01100", "01100", "00000"},
	'.': {"00000", "00000", "00000", "00000", "00000", "01100", "01100"},
	'/': {"00001", "00001", "00010", "00100", "01000", "10000", "10000"},
}

func textWidth(s string, scale int) int { return len([]rune(s)) * 6 * scale }

func drawText(img *image.RGBA, x0, y0 int, s string, scale int) {
	for pass := 0; pass < 2; pass++ {
		col := color.RGBA{16, 16, 16, 255}
		grow := max(1, scale/2)
		if pass == 1 {
			col, grow = color.RGBA{238, 238, 238, 255}, 0
		}
		x := x0
		for _, ch := range s {
			g, ok := glyphs[ch]
			if ok {
				for gy, row := range g {
					for gx, bit := range row {
						if bit != '1' {
							continue
						}
						px, py := x+gx*scale, y0+gy*scale
						for yy := py - grow; yy < py+scale+grow; yy++ {
							for xx := px - grow; xx < px+scale+grow; xx++ {
								if image.Pt(xx, yy).In(img.Rect) {
									img.SetRGBA(xx, yy, col)
								}
							}
						}
					}
				}
			}
			x += 6 * scale
		}
	}
}
