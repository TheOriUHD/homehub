// Package moonrakersim is an in-memory Moonraker/Klipper printer for the
// demo and tests: a Voron-style machine part-way through a long PETG print.
// It serves the REST surface the moonraker driver reads (server/printer
// info, object list and query, webcams, files, history) and the JSON-RPC
// WebSocket at /websocket that streams printer.objects.subscribe updates.
//
// Every value is a function of the wall clock, so the print advances slowly
// (and wraps back to ~60% before it would finish, so a long-running demo is
// always mid-print), heaters hover on their targets, and the chamber warms.
// Nothing here talks to a real printer.
package moonrakersim

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Printer identity, all invented.
const (
	Hostname     = "voron-werkstatt"
	JobFile      = "planetary_gearbox_housing_PETG_0.2mm.gcode"
	CameraName   = "Bed cam"
	totalLayers  = 312
	layerHeight  = 0.2
	totalPrint   = 6*time.Hour + 12*time.Minute // estimated print time
	startPercent = 0.6
	endPercent   = 0.97 // wraps back to startPercent here
	filamentMM   = 18420.0
)

// objects is what /printer/objects/list reports, in Klipper's order.
var objects = []string{
	"webhooks", "configfile", "mcu", "mcu EBBCan",
	"gcode_move", "print_stats", "virtual_sdcard", "display_status", "idle_timeout",
	"toolhead", "extruder", "heater_bed",
	"temperature_sensor chamber", "temperature_sensor raspberry_pi", "temperature_sensor toolhead_board",
	"fan", "heater_fan hotend_fan", "controller_fan electronics", "fan_generic nevermore",
	"neopixel caselight", "output_pin beeper",
	"bed_mesh", "quad_gantry_level", "exclude_object", "firmware_retraction",
	"gcode_macro PRINT_START", "gcode_macro PRINT_END", "gcode_macro LOAD_FILAMENT",
	"gcode_macro UNLOAD_FILAMENT", "gcode_macro PARK", "gcode_macro HEAT_SOAK",
}

var macroDescriptions = map[string]string{
	"PRINT_START":     "Home, heat-soak, QGL, mesh and purge",
	"PRINT_END":       "Retract, park and cool down",
	"LOAD_FILAMENT":   "Heat and load new filament",
	"UNLOAD_FILAMENT": "Heat and unload filament",
	"PARK":            "Park the toolhead at the back",
	"HEAT_SOAK":       "Soak the chamber for 15 minutes",
}

// Sim is one simulated printer. Create with New; safe for concurrent use.
type Sim struct {
	start time.Time

	mu   sync.Mutex
	base string // own origin, for the absolute webcam URLs
	jpeg []byte
	jpAt time.Time
}

// New returns a printer whose print is at ~60% right now.
func New() *Sim { return &Sim{start: time.Now()} }

// SetBase records the sim's own origin ("http://127.0.0.1:port"). The webcam
// list hands out absolute URLs on it: the driver resolves a relative webcam
// path against the printer's port 80, which the sim does not serve.
func (s *Sim) SetBase(base string) {
	s.mu.Lock()
	s.base = strings.TrimRight(base, "/")
	s.mu.Unlock()
}

// Handler serves the Moonraker API.
func (s *Sim) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /server/info", s.serverInfo)
	mux.HandleFunc("GET /printer/info", s.printerInfo)
	mux.HandleFunc("GET /printer/objects/list", func(w http.ResponseWriter, r *http.Request) {
		result(w, map[string]any{"objects": objects})
	})
	mux.HandleFunc("GET /printer/objects/query", s.query)
	mux.HandleFunc("GET /server/webcams/list", func(w http.ResponseWriter, r *http.Request) {
		result(w, map[string]any{"webcams": []any{s.webcam()}})
	})
	mux.HandleFunc("GET /server/webcams/item", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("name") != CameraName {
			fail(w, http.StatusNotFound, "Webcam not found")
			return
		}
		result(w, map[string]any{"webcam": s.webcam()})
	})
	mux.HandleFunc("GET /server/files/list", s.files)
	mux.HandleFunc("GET /server/files/metadata", s.metadata)
	mux.HandleFunc("GET /server/history/list", s.history)
	mux.HandleFunc("GET /webcam/snapshot.jpg", s.snapshot)
	mux.HandleFunc("GET /webcam/stream", s.stream)
	mux.HandleFunc("GET /websocket", s.websocket)
	// Actions are accepted and ignored: the demo is read-only before a
	// request ever gets here, and a sim that changed state on a control
	// call would only drift from the story the screenshots tell.
	for _, p := range []string{"/printer/gcode/script", "/printer/print/pause", "/printer/print/resume",
		"/printer/print/cancel", "/printer/emergency_stop", "/printer/firmware_restart", "/server/webcams/item"} {
		mux.HandleFunc("POST "+p, func(w http.ResponseWriter, r *http.Request) { result(w, "ok") })
	}
	return mux
}

func (s *Sim) serverInfo(w http.ResponseWriter, r *http.Request) {
	result(w, map[string]any{
		"klippy_connected":  true,
		"klippy_state":      "ready",
		"components":        []string{"database", "file_manager", "klippy_apis", "machine", "data_store", "shell_command", "proc_stats", "job_state", "job_queue", "history", "octoprint_compat", "update_manager", "webcam", "announcements"},
		"failed_components": []string{},
		"warnings":          []string{},
		"websocket_count":   2,
		"moonraker_version": "v0.9.3-21-g4a9f2c1",
		"api_version":       []int{1, 5, 0},
	})
}

func (s *Sim) printerInfo(w http.ResponseWriter, r *http.Request) {
	result(w, map[string]any{
		"state":            "ready",
		"state_message":    "Printer is ready",
		"hostname":         Hostname,
		"software_version": "v0.12.0-418-gd7d1c2e5",
		"cpu_info":         "4 core ARM Cortex-A72",
		"klipper_path":     "/home/pi/klipper",
		"python_path":      "/home/pi/klippy-env/bin/python",
	})
}

// query answers /printer/objects/query?extruder&heater_bed&… (bare names
// mean every field; "name=a,b" asks for some fields, which the sim ignores).
func (s *Sim) query(w http.ResponseWriter, r *http.Request) {
	all := s.state(time.Now())
	status := map[string]any{}
	for _, part := range strings.Split(r.URL.RawQuery, "&") {
		if part == "" {
			continue
		}
		name, _, _ := strings.Cut(part, "=")
		if n, err := url.QueryUnescape(name); err == nil {
			name = n
		}
		if v, ok := all[name]; ok {
			status[name] = v
		}
	}
	result(w, map[string]any{"eventtime": s.eventtime(time.Now()), "status": status})
}

func (s *Sim) webcam() map[string]any {
	s.mu.Lock()
	base := s.base
	s.mu.Unlock()
	return map[string]any{
		"name": CameraName, "location": "printer", "service": "mjpegstreamer-adaptive",
		"enabled": true, "icon": "mdiWebcam", "target_fps": 15, "target_fps_idle": 5,
		"stream_url": base + "/webcam/stream", "snapshot_url": base + "/webcam/snapshot.jpg",
		"flip_horizontal": false, "flip_vertical": false, "rotation": 0, "aspect_ratio": "4:3",
		"source": "database", "uid": "0c6f7a52-3a0e-4f4c-9c1e-6d7f2b1a8e11",
	}
}

// ---- the print, as a function of time --------------------------------------

// progress is the job's fraction done at t: 60% at start, then real time
// against the estimate, wrapping before the end.
func (s *Sim) progress(t time.Time) float64 {
	span := (endPercent - startPercent) * totalPrint.Seconds()
	el := math.Mod(t.Sub(s.start).Seconds(), span)
	return startPercent + el/totalPrint.Seconds()
}

func (s *Sim) eventtime(t time.Time) float64 {
	return 81234.5 + t.Sub(s.start).Seconds()
}

// wobble is a smooth, deterministic jitter in [-1,1].
func wobble(sec, seed float64) float64 {
	return (math.Sin(sec/7.3+seed) + 0.6*math.Sin(sec/2.1+seed*3) + 0.3*math.Sin(sec/0.9+seed*5)) / 1.9
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

// state is the full Klipper object state at t.
func (s *Sim) state(t time.Time) map[string]map[string]any {
	sec := t.Sub(s.start).Seconds()
	p := s.progress(t)
	printed := p * totalPrint.Seconds()
	layer := int(math.Ceil(p * totalLayers))
	z := round(float64(layer)*layerHeight, 2)
	// The nozzle traces the part's outline: a 120x90 mm box centred on the bed.
	ang := sec * 0.9
	x := round(175+60*math.Cos(ang)+3*wobble(sec, 1), 3)
	y := round(175+45*math.Sin(ang)+3*wobble(sec, 2), 3)
	e := round(math.Mod(sec*2.4, 1000), 4)
	chamber := 44 + 4*(1-math.Exp(-sec/1800)) + 0.3*wobble(sec, 4)

	st := map[string]map[string]any{
		"webhooks":   {"state": "ready", "state_message": "Printer is ready"},
		"mcu":        {"mcu_version": "v0.12.0-418-gd7d1c2e5", "mcu_constants": map[string]any{"MCU": "stm32f446xx"}, "last_stats": map[string]any{"mcu_awake": 0.012}},
		"mcu EBBCan": {"mcu_version": "v0.12.0-418-gd7d1c2e5", "mcu_constants": map[string]any{"MCU": "stm32g0b1xx"}},
		"gcode_move": {
			"speed_factor": 1.0, "extrude_factor": 1.0, "speed": 7200.0, "absolute_coordinates": true,
			"gcode_position": []float64{x, y, z, e}, "position": []float64{x, y, z, e},
		},
		"print_stats": {
			"state": "printing", "filename": JobFile, "message": "",
			"print_duration": round(printed, 1), "total_duration": round(printed+914, 1),
			"filament_used": round(p*filamentMM, 1),
			"info":          map[string]any{"current_layer": layer, "total_layer": totalLayers},
		},
		"virtual_sdcard": {"progress": round(p, 4), "is_active": true, "file_position": int(p * 28_514_303), "file_path": "/home/pi/printer_data/gcodes/" + JobFile},
		"display_status": {"progress": round(p, 4), "message": fmt.Sprintf("Layer %d/%d", layer, totalLayers)},
		"idle_timeout":   {"state": "Printing", "printing_time": round(printed, 1)},
		"toolhead": {
			"position": []float64{x, y, z, e}, "homed_axes": "xyz", "print_time": round(printed, 1),
			"max_velocity": 400.0, "max_accel": 8000.0, "square_corner_velocity": 5.0,
			"extruder": "extruder", "axis_minimum": []float64{0, 0, -5, 0}, "axis_maximum": []float64{350, 350, 330, 0},
		},
		"extruder": {
			"temperature": round(245+0.6*wobble(sec, 5), 2), "target": 245.0,
			"power": round(0.46+0.05*wobble(sec, 6), 3), "pressure_advance": 0.035, "can_extrude": true,
		},
		"heater_bed": {
			"temperature": round(85+0.25*wobble(sec, 7), 2), "target": 85.0, "power": round(0.31+0.04*wobble(sec, 8), 3),
		},
		"temperature_sensor chamber":        {"temperature": round(chamber, 2), "measured_min_temp": 21.4, "measured_max_temp": round(chamber+0.4, 2)},
		"temperature_sensor raspberry_pi":   {"temperature": round(52+1.5*wobble(sec, 9), 2), "measured_min_temp": 41.2, "measured_max_temp": 56.8},
		"temperature_sensor toolhead_board": {"temperature": round(58+wobble(sec, 10), 2), "measured_min_temp": 23.9, "measured_max_temp": 61.3},
		"fan":                               {"speed": 0.6},
		"heater_fan hotend_fan":             {"speed": 1.0, "rpm": round(7650+120*wobble(sec, 11), 0)},
		"controller_fan electronics":        {"speed": 0.4},
		"fan_generic nevermore":             {"speed": 0.8, "rpm": round(3380+60*wobble(sec, 12), 0)},
		"neopixel caselight":                {"color_data": [][]float64{{1, 0.86, 0.7, 1}, {1, 0.86, 0.7, 1}, {1, 0.86, 0.7, 1}}},
		"output_pin beeper":                 {"value": 0.0},
		"bed_mesh":                          {"profile_name": "default", "mesh_min": []float64{30, 30}, "mesh_max": []float64{320, 320}},
		"quad_gantry_level":                 {"applied": true},
		"exclude_object":                    {"objects": []any{map[string]any{"name": "GEARBOX_HOUSING"}}, "current_object": "GEARBOX_HOUSING", "excluded_objects": []string{}},
		"firmware_retraction":               {"retract_length": 0.5, "retract_speed": 35},
		"gcode_macro PRINT_START":           {},
		"gcode_macro PRINT_END":             {},
		"gcode_macro LOAD_FILAMENT":         {},
		"gcode_macro UNLOAD_FILAMENT":       {},
		"gcode_macro PARK":                  {},
		"gcode_macro HEAT_SOAK":             {},
		"configfile":                        {"settings": configSettings()},
	}
	return st
}

func configSettings() map[string]any {
	out := map[string]any{
		"printer":  map[string]any{"kinematics": "corexy", "max_velocity": 400, "max_accel": 8000},
		"extruder": map[string]any{"nozzle_diameter": 0.4, "filament_diameter": 1.75, "max_temp": 300},
	}
	for name, desc := range macroDescriptions {
		out["gcode_macro "+strings.ToLower(name)] = map[string]any{"description": desc}
	}
	return out
}

// ---- files and history ------------------------------------------------------

type gfile struct {
	name     string
	size     int64
	modified time.Time
	est      float64 // seconds
	filament float64 // mm
}

func (s *Sim) gcodes() []gfile {
	t := s.start
	return []gfile{
		{JobFile, 28_514_303, t.Add(-7 * time.Hour), totalPrint.Seconds(), filamentMM},
		{"cable_chain_link_x20_ASA.gcode", 6_201_887, t.Add(-26 * time.Hour), 5_340, 4_180},
		{"filament_spool_holder_PLA.gcode", 3_904_112, t.Add(-50 * time.Hour), 7_920, 6_020},
		{"calibration_cube_20mm.gcode", 412_966, t.Add(-9 * 24 * time.Hour), 1_140, 820},
		{"raspberry_pi_case_lid_PETG.gcode", 2_118_540, t.Add(-12 * 24 * time.Hour), 3_660, 2_710},
		{"voron_stealthburner_toolhead_ABS.gcode", 9_802_331, t.Add(-21 * 24 * time.Hour), 14_820, 11_900},
	}
}

func (s *Sim) files(w http.ResponseWriter, r *http.Request) {
	var out []map[string]any
	for _, f := range s.gcodes() {
		out = append(out, map[string]any{
			"path": f.name, "modified": float64(f.modified.Unix()), "size": f.size, "permissions": "rw",
		})
	}
	result(w, out)
}

func (s *Sim) metadata(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("filename")
	for _, f := range s.gcodes() {
		if f.name == name {
			result(w, map[string]any{
				"filename": f.name, "size": f.size, "modified": float64(f.modified.Unix()),
				"slicer": "OrcaSlicer", "slicer_version": "2.2.0", "layer_height": layerHeight,
				"first_layer_height": 0.25, "estimated_time": f.est, "filament_total": f.filament,
				"nozzle_diameter": 0.4, "object_height": 62.4,
			})
			return
		}
	}
	fail(w, http.StatusNotFound, "Metadata not available for <"+name+">")
}

func (s *Sim) history(w http.ResponseWriter, r *http.Request) {
	files := s.gcodes()
	now := time.Now()
	started := now.Add(-time.Duration(s.progress(now)*totalPrint.Seconds()+914) * time.Second)
	job := func(id string, f gfile, status string, end time.Time, frac float64) map[string]any {
		dur := f.est * frac
		start := end.Add(-time.Duration(dur+600) * time.Second)
		return map[string]any{
			"job_id": id, "filename": f.name, "status": status, "exists": true,
			"start_time": float64(start.Unix()), "end_time": float64(end.Unix()),
			"print_duration": round(dur, 1), "total_duration": round(dur+600, 1),
			"filament_used": round(f.filament*frac, 1),
			"metadata":      map[string]any{"size": f.size, "estimated_time": f.est, "filament_total": f.filament},
		}
	}
	current := map[string]any{
		"job_id": "0001A4", "filename": JobFile, "status": "in_progress", "exists": true,
		"start_time": float64(started.Unix()), "end_time": nil,
		"print_duration": 0.0, "total_duration": 0.0, "filament_used": 0.0,
		"metadata": map[string]any{"size": files[0].size, "estimated_time": files[0].est, "filament_total": files[0].filament},
	}
	jobs := []any{
		current,
		job("0001A3", files[1], "completed", s.start.Add(-20*time.Hour), 1),
		job("0001A2", files[2], "completed", s.start.Add(-44*time.Hour), 1),
		job("0001A1", files[2], "cancelled", s.start.Add(-47*time.Hour), 0.08),
		job("0001A0", files[3], "completed", s.start.Add(-9*24*time.Hour+time.Hour), 1),
		job("00019F", files[4], "completed", s.start.Add(-12*24*time.Hour+2*time.Hour), 1),
		job("00019E", files[5], "error", s.start.Add(-21*24*time.Hour+5*time.Hour), 0.34),
		job("00019D", files[5], "completed", s.start.Add(-20*24*time.Hour), 1),
	}
	result(w, map[string]any{"count": len(jobs), "jobs": jobs})
}

// ---- envelope ---------------------------------------------------------------

func result(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"result": v})
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "message": msg}})
}

// sortedKeys keeps the WebSocket deltas in a stable order (handy in tests).
func sortedKeys(m map[string]map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
