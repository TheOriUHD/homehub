package grab

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Kind is what a finished file is.
const (
	KindVideo = "video"
	KindAudio = "audio"
	KindImage = "image"
)

// Result describes a finished, phone-ready file.
type Result struct {
	Kind       string
	Ext        string
	Mime       string
	Bytes      int64
	Width      int
	Height     int
	DurationMs int64
	HasAudio   bool
	HasThumb   bool
	Note       string
}

type probeStream struct {
	CodecType      string            `json:"codec_type"`
	CodecName      string            `json:"codec_name"`
	PixFmt         string            `json:"pix_fmt"`
	Width          int               `json:"width"`
	Height         int               `json:"height"`
	NbFrames       string            `json:"nb_frames"`
	Duration       string            `json:"duration"`
	ColorTransfer  string            `json:"color_transfer"`
	Disposition    map[string]int    `json:"disposition"`
	Tags           map[string]string `json:"tags"`
	SampleAspectRN string            `json:"sample_aspect_ratio"`
}

// Probe is the part of ffprobe's report the decisions need.
type Probe struct {
	Streams []probeStream `json:"streams"`
	Format  struct {
		Name     string `json:"format_name"`
		Duration string `json:"duration"`
	} `json:"format"`
}

func (p *Probe) video() *probeStream {
	for i := range p.Streams {
		s := &p.Streams[i]
		if s.CodecType == "video" && s.Disposition["attached_pic"] == 0 {
			return s
		}
	}
	return nil
}

func (p *Probe) cover() *probeStream {
	for i := range p.Streams {
		s := &p.Streams[i]
		if s.CodecType == "video" && s.Disposition["attached_pic"] == 1 {
			return s
		}
	}
	return nil
}

func (p *Probe) audio() *probeStream {
	for i := range p.Streams {
		if p.Streams[i].CodecType == "audio" {
			return &p.Streams[i]
		}
	}
	return nil
}

func (p *Probe) seconds() float64 {
	f, _ := strconv.ParseFloat(p.Format.Duration, 64)
	if f > 0 {
		return f
	}
	if v := p.video(); v != nil {
		f, _ = strconv.ParseFloat(v.Duration, 64)
	}
	return f
}

// still-image codecs ffprobe reports as "video" streams.
var imageCodecs = map[string]bool{
	"mjpeg": true, "png": true, "webp": true, "bmp": true, "tiff": true, "gif": true,
	"avif": true, "heic": true, "jpegxl": true, "jpeg2000": true, "ppm": true, "pgm": true, "apng": true,
}

func frames(s *probeStream) int {
	n, _ := strconv.Atoi(s.NbFrames)
	return n
}

// ProbeFile runs ffprobe on a file.
func (m *Media) ProbeFile(ctx context.Context, path string) (*Probe, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	dir := filepath.Dir(path)
	cmd := m.runner.Command(ctx, dir, Env(dir), m.ffprobe,
		"-v", "error", "-protocol_whitelist", "file", "-print_format", "json",
		"-show_format", "-show_streams", path)
	var sb strings.Builder
	if err := m.runner.Run(ctx, cmd, func(stream, line string) {
		if stream == "stdout" {
			sb.WriteString(line)
			sb.WriteByte('\n')
		}
	}); err != nil {
		return nil, fmt.Errorf("not a readable media file: %s", oneLine(err.Error()))
	}
	var p Probe
	if err := json.Unmarshal([]byte(sb.String()), &p); err != nil {
		return nil, fmt.Errorf("not a readable media file")
	}
	if len(p.Streams) == 0 {
		return nil, fmt.Errorf("not a readable media file")
	}
	return &p, nil
}

// plan is what to do with one downloaded file.
type plan struct {
	kind  string
	ext   string
	keep  bool     // the file is already right: move it as it is
	args  []string // ffmpeg arguments between the input and the output (when !keep)
	note  string
	probe *Probe
}

// maxEdge is the largest picture edge a phone's hardware decoder is
// guaranteed to take (H.264 level 5.2 and HEVC level 5.1 top out at 4096).
const maxEdge = 4096

// transcodeEdge is the box a too-large video is scaled into.
const transcodeEdge = 3840

var scaleFilter = fmt.Sprintf("scale=w='min(%d,iw)':h='min(%d,ih)':force_original_aspect_ratio=decrease:force_divisible_by=2", transcodeEdge, transcodeEdge)

func isHDR(s *probeStream) bool {
	return s.ColorTransfer == "smpte2084" || s.ColorTransfer == "arib-std-b67"
}

// decide chooses what a downloaded file needs to become something an iPhone
// or Android phone plays and the Photos app accepts, losing as little as
// possible: files that are already right are moved untouched, files with one
// incompatible stream have only that stream re-encoded, and nothing is ever
// re-encoded to a lower quality than the source.
func decide(p *Probe, srcExt string) plan {
	srcExt = strings.ToLower(strings.TrimPrefix(srcExt, "."))
	v, a := p.video(), p.audio()

	if v != nil && a == nil && frames(v) <= 1 {
		switch srcExt {
		case "avif":
			return plan{kind: KindImage, ext: "png", note: "converted to PNG for compatibility",
				args: []string{"-frames:v", "1", "-c:v", "png"}, probe: p}
		case "heic", "heif":
			return plan{kind: KindImage, ext: "heic", keep: true, probe: p}
		}
	}
	if v != nil && imageCodecs[v.CodecName] && a == nil {
		n := frames(v)
		animated := n > 1 || (n == 0 && (v.CodecName == "gif" || v.CodecName == "webp" || v.CodecName == "apng") && p.seconds() > 0.2)
		switch {
		case !animated && (v.CodecName == "mjpeg"):
			return plan{kind: KindImage, ext: "jpg", keep: true, probe: p}
		case !animated && v.CodecName == "png":
			return plan{kind: KindImage, ext: "png", keep: true, probe: p}
		case v.CodecName == "gif":
			return plan{kind: KindImage, ext: "gif", keep: true, probe: p}
		case animated:
			// An animated WebP/APNG does not play in the Photos app; as a looping
			// H.264 video it does.
			return plan{kind: KindVideo, ext: "mp4", note: "animation converted to video",
				args: []string{"-an", "-c:v", "libx264", "-preset", "slow", "-crf", "16", "-pix_fmt", "yuv420p", "-profile:v", "high",
					"-vf", "pad=ceil(iw/2)*2:ceil(ih/2)*2", "-movflags", "+faststart"}, probe: p}
		default:
			// WebP, AVIF, BMP, TIFF and the rest become lossless PNG.
			return plan{kind: KindImage, ext: "png", note: "converted to PNG for compatibility",
				args: []string{"-frames:v", "1", "-c:v", "png"}, probe: p}
		}
	}

	if v == nil {
		if a == nil {
			return plan{kind: "", probe: p}
		}
		switch a.CodecName {
		case "mp3":
			return plan{kind: KindAudio, ext: "mp3", keep: true, probe: p}
		case "flac":
			return plan{kind: KindAudio, ext: "flac", keep: true, probe: p}
		case "alac":
			return plan{kind: KindAudio, ext: "m4a", keep: srcExt == "m4a" || srcExt == "mp4", probe: p,
				args: []string{"-vn", "-c:a", "copy", "-movflags", "+faststart"}}
		case "aac":
			if srcExt == "m4a" || srcExt == "mp4" {
				return plan{kind: KindAudio, ext: "m4a", keep: true, probe: p}
			}
			return plan{kind: KindAudio, ext: "m4a", probe: p,
				args: []string{"-vn", "-c:a", "copy", "-movflags", "+faststart"}}
		case "pcm_s16le", "pcm_s24le", "pcm_s32le", "pcm_f32le":
			if p.Format.Name == "wav" {
				return plan{kind: KindAudio, ext: "wav", keep: true, probe: p}
			}
		}
		return plan{kind: KindAudio, ext: "m4a", note: "converted to AAC for compatibility", probe: p,
			args: []string{"-vn", "-c:a", "aac", "-b:a", "256k", "-movflags", "+faststart"}}
	}

	// Video.
	pix := v.PixFmt
	sizeOK := v.Width <= maxEdge && v.Height <= maxEdge
	vcopy := false
	hevc := v.CodecName == "hevc"
	switch v.CodecName {
	case "h264":
		vcopy = sizeOK && (pix == "yuv420p" || pix == "yuvj420p")
	case "hevc":
		vcopy = sizeOK && (pix == "yuv420p" || pix == "yuv420p10le")
	}
	acopy := true
	if a != nil {
		switch a.CodecName {
		case "aac", "mp3", "alac", "ac3", "eac3":
		default:
			acopy = false
		}
	}

	args := []string{"-map", "0:v:0", "-map", "0:a:0?", "-sn", "-dn"}
	var notes []string
	switch {
	case vcopy && hevc:
		args = append(args, "-c:v", "copy", "-tag:v", "hvc1")
	case vcopy:
		args = append(args, "-c:v", "copy")
	case isHDR(v):
		// HDR source in a codec phones cannot play: keep the dynamic range in
		// 10-bit HEVC rather than flattening it to 8-bit H.264.
		args = append(args, "-c:v", "libx265", "-preset", "medium", "-crf", "18", "-pix_fmt", "yuv420p10le", "-tag:v", "hvc1")
		if !sizeOK {
			args = append(args, "-vf", scaleFilter)
		}
		notes = append(notes, "re-encoded to HEVC for compatibility")
	default:
		args = append(args, "-c:v", "libx264", "-preset", "fast", "-crf", "17", "-pix_fmt", "yuv420p", "-profile:v", "high",
			"-vf", scaleFilter)
		if !sizeOK {
			notes = append(notes, "scaled to fit a phone's decoder")
		} else {
			notes = append(notes, "re-encoded to H.264 for compatibility")
		}
	}
	if acopy {
		args = append(args, "-c:a", "copy")
	} else {
		args = append(args, "-c:a", "aac", "-b:a", "256k")
		notes = append(notes, "audio converted to AAC")
	}
	args = append(args, "-movflags", "+faststart")

	keep := vcopy && acopy && (srcExt == "mp4" || srcExt == "m4v") && strings.Contains(p.Format.Name, "mp4")
	return plan{kind: KindVideo, ext: "mp4", keep: keep, args: args, note: strings.Join(notes, ", "), probe: p}
}

var mimes = map[string]string{
	"mp4": "video/mp4", "m4a": "audio/mp4", "mp3": "audio/mpeg", "flac": "audio/flac", "wav": "audio/wav",
	"jpg": "image/jpeg", "png": "image/png", "gif": "image/gif", "heic": "image/heic",
}

// Mime is the content type for a finished file's extension.
func Mime(ext string) string {
	if m, ok := mimes[ext]; ok {
		return m
	}
	return "application/octet-stream"
}

// Media runs ffprobe and ffmpeg.
type Media struct {
	runner  *Runner
	ffmpeg  string
	ffprobe string
}

// NewMedia finds ffmpeg and ffprobe. It returns nil when either is missing.
func NewMedia(r *Runner) *Media {
	ff, err1 := exec.LookPath("ffmpeg")
	fp, err2 := exec.LookPath("ffprobe")
	if err1 != nil || err2 != nil {
		return nil
	}
	return &Media{runner: r, ffmpeg: ff, ffprobe: fp}
}

// Normalize turns a downloaded file into a phone-ready one at dst (the
// extension is added) and a thumbnail beside it. A file that is already right
// is only renamed, so its quality is exactly what the source served.
func (m *Media) Normalize(ctx context.Context, src, dstBase string) (Result, error) {
	p, err := m.ProbeFile(ctx, src)
	if err != nil {
		return Result{}, err
	}
	pl := decide(p, filepath.Ext(src))
	if pl.kind == "" {
		return Result{}, fmt.Errorf("the download holds no video, audio or picture")
	}
	dst := dstBase + "." + pl.ext
	if pl.keep {
		if err := os.Rename(src, dst); err != nil {
			return Result{}, err
		}
	} else {
		dir := filepath.Dir(dst)
		args := []string{"-y", "-hide_banner", "-loglevel", "error", "-nostdin", "-protocol_whitelist", "file", "-i", src}
		args = append(args, pl.args...)
		args = append(args, dst)
		cctx, cancel := context.WithTimeout(ctx, 25*time.Minute)
		defer cancel()
		if err := m.runner.Run(cctx, m.runner.Command(cctx, dir, Env(dir), m.ffmpeg, args...), nil); err != nil {
			_ = os.Remove(dst)
			return Result{}, fmt.Errorf("could not convert for phones: %s", oneLine(err.Error()))
		}
		_ = os.Remove(src)
	}
	fi, err := os.Stat(dst)
	if err != nil || fi.Size() == 0 {
		return Result{}, fmt.Errorf("the conversion produced no file")
	}
	// Describe what is actually there now, not what was planned.
	out, err := m.ProbeFile(ctx, dst)
	if err != nil {
		return Result{}, err
	}
	res := Result{Kind: pl.kind, Ext: pl.ext, Mime: Mime(pl.ext), Bytes: fi.Size(), Note: pl.note}
	if v := out.video(); v != nil {
		res.Width, res.Height = v.Width, v.Height
	} else if c := out.cover(); c != nil {
		res.Width, res.Height = c.Width, c.Height
	}
	res.DurationMs = int64(out.seconds() * 1000)
	res.HasAudio = out.audio() != nil
	if res.Kind == KindImage {
		res.DurationMs = 0
	}
	if m.thumb(ctx, dst, dstBase+".thumb.jpg", res) {
		res.HasThumb = true
	}
	return res, nil
}

// thumb writes a small JPEG still of the file: a frame from a video, the
// picture itself, or an audio file's cover art.
func (m *Media) thumb(ctx context.Context, src, dst string, r Result) bool {
	if r.Kind == KindAudio && r.Width == 0 {
		return false
	}
	dir := filepath.Dir(dst)
	args := []string{"-y", "-hide_banner", "-loglevel", "error", "-nostdin", "-protocol_whitelist", "file"}
	if r.Kind == KindVideo && r.DurationMs > 2000 {
		args = append(args, "-ss", "1")
	}
	args = append(args, "-i", src, "-frames:v", "1", "-an", "-vf", "scale='min(640,iw)':-2", "-q:v", "4", dst)
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := m.runner.Run(cctx, m.runner.Command(cctx, dir, Env(dir), m.ffmpeg, args...), nil); err != nil {
		_ = os.Remove(dst)
		return false
	}
	st, err := os.Stat(dst)
	return err == nil && st.Size() > 0
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " ")), " ")
}
