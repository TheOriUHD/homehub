package moonrakersim

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"time"
)

// The webcam is a drawn frame, not a photo: an enclosure, the textured bed,
// the part at its current height (layer lines on the front, perimeters and
// infill on the top, a bore through the middle) and the toolhead over it.
// Pure image/jpeg, no assets.

const camW, camH = 640, 480

// project maps printer space to the frame: x in mm from the bed centre
// (-175..175), d is depth across the bed (0 front, 1 back), z in mm up.
func project(x, d, z float64) (float64, float64) {
	s := (260 - 90*d) / 175 // px per mm, shrinking with depth
	return 320 + x*s, 440 - 140*d - z*s*0.9
}

type canvas struct{ img *image.RGBA }

func (c canvas) set(x, y float64, col color.RGBA) {
	xi, yi := int(x), int(y)
	if xi < 0 || yi < 0 || xi >= camW || yi >= camH {
		return
	}
	c.img.SetRGBA(xi, yi, col)
}

func (c canvas) rect(x0, y0, x1, y1 int, col color.RGBA) {
	for y := max(0, y0); y < min(camH, y1); y++ {
		for x := max(0, x0); x < min(camW, x1); x++ {
			c.img.SetRGBA(x, y, col)
		}
	}
}

func shade(col color.RGBA, f float64) color.RGBA {
	cl := func(v uint8) uint8 { return uint8(math.Max(0, math.Min(255, float64(v)*f))) }
	return color.RGBA{cl(col.R), cl(col.G), cl(col.B), 255}
}

// Frame renders the camera view at t.
func (s *Sim) Frame(t time.Time) []byte {
	img := image.NewRGBA(image.Rect(0, 0, camW, camH))
	c := canvas{img}
	rng := rand.New(rand.NewPCG(7, uint64(t.Unix()/2)))

	// Enclosure: dark panels, lit warm from the caselight at the top.
	for y := 0; y < camH; y++ {
		for x := 0; x < camW; x++ {
			g := 1 - float64(y)/camH*0.5
			c.img.SetRGBA(x, y, shade(color.RGBA{46, 44, 48, 255}, g))
		}
	}
	frame := color.RGBA{28, 28, 31, 255}
	c.rect(0, 0, 34, camH, frame)
	c.rect(camW-34, 0, camW, camH, frame)
	c.rect(0, 0, camW, 26, frame)
	c.rect(110, 26, 128, 300, shade(frame, 1.3)) // rear uprights
	c.rect(512, 26, 530, 300, shade(frame, 1.3))
	c.rect(34, 26, camW-34, 34, color.RGBA{255, 226, 180, 255}) // LED strip

	// Bed: textured PEI on a black carrier, with its frame edge in front.
	for d := 0.0; d <= 1.0; d += 0.0015 {
		for x := -175.0; x <= 175; x += 0.35 {
			px, py := project(x, d, 0)
			grain := 0.92 + 0.08*math.Sin(x*1.7+d*900)*math.Sin(x*0.31-d*400)
			light := 0.75 + 0.3*d
			c.set(px, py, shade(color.RGBA{178, 138, 74, 255}, grain*light))
		}
	}
	for y := 440; y < 452; y++ {
		x0, _ := project(-175, 0, 0)
		x1, _ := project(175, 0, 0)
		for x := int(x0); x <= int(x1); x++ {
			c.set(float64(x), float64(y), color.RGBA{22, 22, 24, 255})
		}
	}

	// The part: a gearbox housing, 120 x 90 mm, 62.4 mm tall when done.
	p := s.progress(t)
	h := p * 62.4
	const d0, d1 = 0.34, 0.60
	petg := color.RGBA{232, 108, 34, 255}
	// Front face: layer lines every 0.2 mm.
	for z := 0.0; z <= h; z += 0.1 {
		layer := int(z / layerHeight)
		f := 0.78
		if layer%2 == 0 {
			f = 0.86
		}
		for x := -60.0; x <= 60; x += 0.3 {
			px, py := project(x, d0, z)
			edge := 1.0
			if x < -58 || x > 58 {
				edge = 0.8
			}
			c.set(px, py, shade(petg, f*edge))
		}
	}
	// Top face: two perimeters, diagonal infill, and the bore.
	for d := d0; d <= d1; d += 0.0007 {
		for x := -60.0; x <= 60; x += 0.3 {
			ymm := (d - d0) / (d1 - d0) * 90 // 0..90 mm deep
			r := math.Hypot(x, ymm-45)
			var f float64
			switch {
			case r < 21:
				f = 0.3 + 0.25*(ymm-24)/42 // the bore: a dark well, lit from the front
			case r < 24:
				f = 1.0
			case x < -56 || x > 56 || ymm < 4 || ymm > 86:
				f = 1.05
			default:
				f = 0.5
				if math.Mod(math.Abs(x+ymm), 9) < 1 || math.Mod(math.Abs(x-ymm+120), 9) < 1 {
					f = 0.95
				}
			}
			px, py := project(x, d, h)
			c.set(px, py, shade(petg, f))
		}
	}

	// Gantry and toolhead over the part, moving along its outline.
	sec := t.Sub(s.start).Seconds()
	nx := 60 * math.Cos(sec*0.9)
	tx, ty := project(nx, 0.5, h+1)
	_, gy := project(0, 0.5, h+48)
	c.rect(34, int(gy)-10, camW-34, int(gy)+10, color.RGBA{36, 36, 40, 255})
	c.rect(34, int(gy)-10, camW-34, int(gy)-7, color.RGBA{70, 70, 76, 255})
	body := color.RGBA{24, 24, 26, 255}
	c.rect(int(tx)-42, int(gy)-30, int(tx)+42, int(ty)-14, body)
	c.rect(int(tx)-36, int(gy)-24, int(tx)+36, int(gy)-18, color.RGBA{200, 30, 36, 255}) // red accent
	c.rect(int(tx)-10, int(ty)-14, int(tx)+10, int(ty)-6, color.RGBA{150, 150, 150, 255})
	for i := 0; i < 6; i++ { // nozzle tip
		c.rect(int(tx)-5+i, int(ty)-6+i, int(tx)+6-i, int(ty)-5+i, color.RGBA{214, 168, 64, 255})
	}

	// Vignette and sensor grain.
	for y := 0; y < camH; y++ {
		for x := 0; x < camW; x++ {
			dx, dy := float64(x-camW/2)/camW, float64(y-camH/2)/camH
			f := 1 - 0.9*(dx*dx+dy*dy)
			px := img.RGBAAt(x, y)
			n := float64(rng.IntN(9) - 4)
			adj := func(v uint8) uint8 { return uint8(math.Max(0, math.Min(255, float64(v)*f+n))) }
			img.SetRGBA(x, y, color.RGBA{adj(px.R), adj(px.G), adj(px.B), 255})
		}
	}

	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 82})
	return buf.Bytes()
}

// jpegNow returns a frame no older than a second.
func (s *Sim) jpegNow() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.jpeg == nil || now.Sub(s.jpAt) > time.Second {
		s.jpeg, s.jpAt = s.Frame(now), now
	}
	return s.jpeg
}

func (s *Sim) snapshot(w http.ResponseWriter, r *http.Request) {
	b := s.jpegNow()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", fmt.Sprint(len(b)))
	_, _ = w.Write(b)
}

// stream is an MJPEG stream (multipart/x-mixed-replace) at one frame a second.
func (s *Sim) stream(w http.ResponseWriter, r *http.Request) {
	const boundary = "homehubsimframe"
	w.Header().Set("Content-Type", "multipart/x-mixed-replace;boundary="+boundary)
	rc := http.NewResponseController(w)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		b := s.jpegNow()
		if _, err := fmt.Fprintf(w, "--%s\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", boundary, len(b)); err != nil {
			return
		}
		if _, err := w.Write(b); err != nil {
			return
		}
		if _, err := io.WriteString(w, "\r\n"); err != nil {
			return
		}
		_ = rc.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}
