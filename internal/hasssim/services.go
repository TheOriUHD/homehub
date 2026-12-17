package hasssim

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

// services lists what each domain answers; anything else is not_found, as in
// Home Assistant.
var services = map[string][]string{
	"light":         {"turn_on", "turn_off", "toggle"},
	"switch":        {"turn_on", "turn_off", "toggle"},
	"climate":       {"set_temperature", "set_hvac_mode", "set_preset_mode", "turn_on", "turn_off", "toggle"},
	"cover":         {"open_cover", "close_cover", "stop_cover", "set_cover_position", "toggle"},
	"media_player":  {"turn_on", "turn_off", "toggle", "media_play", "media_pause", "media_play_pause", "media_stop", "media_next_track", "media_previous_track", "volume_set", "volume_mute", "volume_up", "volume_down", "select_source"},
	"vacuum":        {"start", "pause", "stop", "return_to_base", "locate", "clean_spot", "set_fan_speed"},
	"lock":          {"lock", "unlock", "open"},
	"automation":    {"turn_on", "turn_off", "toggle", "trigger", "reload"},
	"script":        {"turn_on", "turn_off", "toggle", "reload"},
	"scene":         {"turn_on", "reload"},
	"homeassistant": {"turn_on", "turn_off", "toggle", "update_entity", "reload_all"},
}

func hasService(domain, service string) bool {
	for _, s := range services[domain] {
		if s == service {
			return true
		}
	}
	// Scripts are also callable as script.<object_id>.
	return domain == "script" && service != ""
}

func (s *Server) callService(id int64, msg map[string]json.RawMessage) map[string]any {
	var req struct {
		Domain      string         `json:"domain"`
		Service     string         `json:"service"`
		ServiceData map[string]any `json:"service_data"`
		Target      struct {
			EntityID any `json:"entity_id"`
		} `json:"target"`
	}
	raw, _ := json.Marshal(msg)
	if err := json.Unmarshal(raw, &req); err != nil {
		return fail(id, "invalid_format", err.Error())
	}
	if !hasService(req.Domain, req.Service) {
		return fail(id, "not_found", fmt.Sprintf("Service %s.%s not found.", req.Domain, req.Service))
	}
	data := req.ServiceData
	if data == nil {
		data = map[string]any{}
	}
	targets := entityIDs(req.Target.EntityID)
	if len(targets) == 0 {
		targets = entityIDs(data["entity_id"])
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ctxSeq++
	now := time.Now().UTC()
	for _, eid := range targets {
		e, found := s.entities[eid]
		if !found {
			continue
		}
		domain := req.Domain
		service := req.Service
		if domain == "homeassistant" {
			domain = strings.SplitN(eid, ".", 2)[0]
			if service == "update_entity" || service == "reload_all" {
				continue
			}
		} else if !strings.HasPrefix(eid, domain+".") {
			continue // HA only applies a domain's service to that domain's entities
		}
		if domain == "script" && service != "turn_on" && service != "turn_off" && service != "toggle" && service != "reload" {
			if eid != "script."+service {
				continue
			}
			service = "turn_on"
		}
		old := e.snapshot()
		if errMsg := s.apply(e, domain, service, data, now); errMsg != "" {
			return fail(id, "invalid_format", errMsg)
		}
		e.updated = now
		if e.state != old["state"] {
			e.changed = now
		}
		s.broadcastLocked(eid, old, e.snapshot())
	}
	return ok(id, map[string]any{
		"context":  map[string]any{"id": fmt.Sprintf("01JG%022X", s.ctxSeq), "parent_id": nil, "user_id": "0f1e2d3c4b5a69788796a5b4c3d2e1f0"},
		"response": nil,
	})
}

func entityIDs(v any) []string {
	switch x := v.(type) {
	case string:
		var out []string
		for _, p := range strings.Split(x, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	case []any:
		var out []string
		for _, p := range x {
			if str, ok := p.(string); ok {
				out = append(out, str)
			}
		}
		return out
	}
	return nil
}

func num(data map[string]any, key string) (float64, bool, string) {
	v, present := data[key]
	if !present {
		return 0, false, ""
	}
	f, ok := v.(float64)
	if !ok {
		return 0, false, fmt.Sprintf("expected a number for dictionary value @ data['%s']", key)
	}
	return f, true, ""
}

// apply changes one entity's state for a service; it returns a validation
// message on bad data.
func (s *Server) apply(e *entity, domain, service string, data map[string]any, now time.Time) string {
	toggle := func(on, off string) string {
		if e.state == on {
			return off
		}
		return on
	}
	if service == "toggle" {
		switch domain {
		case "light", "switch", "automation", "media_player":
			if e.state == "off" {
				service = "turn_on"
			} else {
				service = "turn_off"
			}
		case "climate":
			if e.state == "off" {
				service = "turn_on"
			} else {
				service = "turn_off"
			}
		case "cover":
			e.state = toggle("open", "closed")
			e.attrs["current_position"] = map[string]int{"open": 100, "closed": 0}[e.state]
			return ""
		case "script":
			service = "turn_on"
		}
	}

	switch domain {
	case "light":
		if service == "turn_off" {
			e.state = "off"
			e.attrs["brightness"], e.attrs["color_mode"] = nil, nil
			return ""
		}
		return lightOn(e, data)
	case "switch":
		e.state = onOff(service == "turn_on")
	case "automation":
		switch service {
		case "turn_on", "turn_off":
			e.state = onOff(service == "turn_on")
		case "trigger":
			e.attrs["last_triggered"] = now.Format(time.RFC3339Nano)
		}
	case "script":
		if service == "turn_on" {
			e.attrs["last_triggered"] = now.Format(time.RFC3339Nano)
		}
	case "scene":
		if service == "turn_on" {
			e.state = now.Format(time.RFC3339Nano)
		}
	case "lock":
		switch service {
		case "lock":
			e.state = "locked"
		case "unlock", "open":
			e.state = "unlocked"
		}
	case "cover":
		pos := -1
		switch service {
		case "open_cover":
			pos = 100
		case "close_cover":
			pos = 0
		case "set_cover_position":
			p, present, bad := num(data, "position")
			if bad != "" {
				return bad
			}
			if !present || p < 0 || p > 100 {
				return "value must be between 0 and 100 for dictionary value @ data['position']"
			}
			pos = int(p)
		}
		if pos >= 0 {
			e.attrs["current_position"] = pos
			e.state = "open"
			if pos == 0 {
				e.state = "closed"
			}
		}
	case "climate":
		switch service {
		case "set_temperature":
			t, present, bad := num(data, "temperature")
			if bad != "" {
				return bad
			}
			if !present {
				return "required key not provided @ data['temperature']"
			}
			if t < 5 || t > 30 {
				return fmt.Sprintf("Provided temperature %.1f is not valid. Accepted range is 5.0 to 30.0.", t)
			}
			e.attrs["temperature"] = math.Round(t*2) / 2
			if mode, ok := data["hvac_mode"].(string); ok {
				e.state = mode
			}
		case "set_hvac_mode":
			mode, _ := data["hvac_mode"].(string)
			if mode != "off" && mode != "heat" && mode != "auto" {
				return fmt.Sprintf("value must be one of ['auto', 'heat', 'off'] for dictionary value @ data['hvac_mode'] (got %q)", mode)
			}
			e.state = mode
		case "set_preset_mode":
			mode, _ := data["preset_mode"].(string)
			e.attrs["preset_mode"] = mode
		case "turn_on":
			e.state = "heat"
		case "turn_off":
			e.state = "off"
		}
		climateAction(e)
	case "media_player":
		return s.media(e, service, data, now)
	case "vacuum":
		switch service {
		case "start", "clean_spot":
			e.state = "cleaning"
		case "pause":
			e.state = "paused"
		case "stop":
			e.state = "idle"
		case "return_to_base":
			e.state = "returning"
		case "set_fan_speed":
			if speed, ok := data["fan_speed"].(string); ok {
				e.attrs["fan_speed"] = speed
			}
		}
		if e.state == "cleaning" || e.state == "returning" {
			e.changed = now // the clock in vacuumStep runs from here
		}
	}
	return ""
}

func lightOn(e *entity, data map[string]any) string {
	e.state = "on"
	modes, _ := e.attrs["supported_color_modes"].([]string)
	supports := func(m string) bool {
		for _, x := range modes {
			if x == m {
				return true
			}
		}
		return false
	}
	bri, _ := e.attrs["brightness"].(int)
	if bri == 0 {
		bri = 255
	}
	if v, present, bad := num(data, "brightness"); bad != "" {
		return bad
	} else if present {
		bri = int(math.Max(0, math.Min(255, v)))
	}
	if v, present, bad := num(data, "brightness_pct"); bad != "" {
		return bad
	} else if present {
		bri = int(math.Round(math.Max(0, math.Min(100, v)) * 255 / 100))
	}
	if bri == 0 {
		e.state = "off"
		e.attrs["brightness"], e.attrs["color_mode"] = nil, nil
		return ""
	}
	e.attrs["brightness"] = bri
	if e.attrs["color_mode"] == nil {
		e.attrs["color_mode"] = modes[0]
	}
	if v, present, bad := num(data, "color_temp_kelvin"); bad != "" {
		return bad
	} else if present && supports("color_temp") {
		e.attrs["color_temp_kelvin"] = int(math.Max(2202, math.Min(6535, v)))
		e.attrs["color_mode"] = "color_temp"
		delete(e.attrs, "hs_color")
		delete(e.attrs, "rgb_color")
	}
	if hs, okHS := floats(data["hs_color"], 2); okHS && supports("hs") {
		e.attrs["hs_color"] = hs
		e.attrs["rgb_color"] = hsToRGB(hs[0], hs[1])
		e.attrs["color_mode"] = "hs"
	}
	if rgb, okRGB := floats(data["rgb_color"], 3); okRGB && supports("hs") {
		h, sat := rgbToHS(rgb[0], rgb[1], rgb[2])
		e.attrs["hs_color"] = []float64{h, sat}
		e.attrs["rgb_color"] = []int{int(rgb[0]), int(rgb[1]), int(rgb[2])}
		e.attrs["color_mode"] = "hs"
	}
	return ""
}

func floats(v any, n int) ([]float64, bool) {
	list, ok := v.([]any)
	if !ok || len(list) != n {
		return nil, false
	}
	out := make([]float64, n)
	for i, x := range list {
		f, ok := x.(float64)
		if !ok {
			return nil, false
		}
		out[i] = f
	}
	return out, true
}

func rgbToHS(r, g, b float64) (float64, float64) {
	r, g, b = r/255, g/255, b/255
	maxC := math.Max(r, math.Max(g, b))
	minC := math.Min(r, math.Min(g, b))
	d := maxC - minC
	var h float64
	switch {
	case d == 0:
		h = 0
	case maxC == r:
		h = 60 * math.Mod((g-b)/d, 6)
	case maxC == g:
		h = 60 * ((b-r)/d + 2)
	default:
		h = 60 * ((r-g)/d + 4)
	}
	if h < 0 {
		h += 360
	}
	sat := 0.0
	if maxC > 0 {
		sat = d / maxC * 100
	}
	return round(h, 3), round(sat, 3)
}

func hsToRGB(h, sat float64) []int {
	sat /= 100
	c := sat
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := 1 - c
	var r, g, b float64
	switch {
	case h < 60:
		r, g = c, x
	case h < 120:
		r, g = x, c
	case h < 180:
		g, b = c, x
	case h < 240:
		g, b = x, c
	case h < 300:
		r, b = x, c
	default:
		r, b = c, x
	}
	return []int{int(math.Round((r + m) * 255)), int(math.Round((g + m) * 255)), int(math.Round((b + m) * 255))}
}

func (s *Server) media(e *entity, service string, data map[string]any, now time.Time) string {
	setTrack := func() {
		t := playlist[s.track%len(playlist)]
		e.attrs["media_title"], e.attrs["media_artist"], e.attrs["media_album_name"] = t.title, t.artist, t.album
		e.attrs["media_position"] = 0
		e.attrs["media_position_updated_at"] = now.Format(time.RFC3339)
	}
	switch service {
	case "turn_on":
		if e.state == "off" {
			e.state = "idle"
		}
	case "turn_off":
		e.state = "off"
	case "media_play":
		e.state = "playing"
	case "media_pause":
		e.state = "paused"
	case "media_play_pause":
		if e.state == "playing" {
			e.state = "paused"
		} else {
			e.state = "playing"
		}
	case "media_stop":
		e.state = "idle"
	case "media_next_track":
		s.track++
		setTrack()
	case "media_previous_track":
		s.track += len(playlist) - 1
		setTrack()
	case "volume_set":
		v, present, bad := num(data, "volume_level")
		if bad != "" {
			return bad
		}
		if !present || v < 0 || v > 1 {
			return "value must be at most 1 for dictionary value @ data['volume_level']"
		}
		e.attrs["volume_level"] = round(v, 2)
	case "volume_up", "volume_down":
		v, _ := e.attrs["volume_level"].(float64)
		if service == "volume_up" {
			v = math.Min(1, v+0.05)
		} else {
			v = math.Max(0, v-0.05)
		}
		e.attrs["volume_level"] = round(v, 2)
	case "volume_mute":
		muted, _ := data["is_volume_muted"].(bool)
		e.attrs["is_volume_muted"] = muted
	case "select_source":
		if src, ok := data["source"].(string); ok {
			e.attrs["source"] = src
		}
	}
	return ""
}
