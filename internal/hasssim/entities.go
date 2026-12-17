package hasssim

import (
	"fmt"
	"strconv"
	"time"
)

// The invented home: seven areas, devices in them, and the entities those
// devices expose, mostly healthy (one motion sensor's battery is running low).

type area struct {
	id, name, icon string
}

var areas = []area{
	{"living_room", "Living room", "mdi:sofa"},
	{"kitchen", "Kitchen", "mdi:silverware-fork-knife"},
	{"bedroom", "Bedroom", "mdi:bed"},
	{"office", "Office", "mdi:desk"},
	{"bathroom", "Bathroom", "mdi:shower"},
	{"hallway", "Hallway", "mdi:door"},
	{"garden", "Garden", "mdi:flower"},
}

type device struct {
	id, name, area, manufacturer, model, sw string
}

type entity struct {
	id       string
	device   string // device id; the entity inherits its area
	area     string // set only for entities without a device
	platform string
	category string // "", "diagnostic", "config"
	hidden   bool

	state   string
	attrs   map[string]any
	changed time.Time
	updated time.Time

	// live, when set, derives the state from the clock (sensors).
	live func(t time.Time) string
}

func f1(v float64) string { return strconv.FormatFloat(round(v, 1), 'f', 1, 64) }
func f0(v float64) string { return strconv.FormatFloat(round(v, 0), 'f', 0, 64) }
func f2(v float64) string { return strconv.FormatFloat(round(v, 2), 'f', 2, 64) }

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// seed builds the home as it stands at now.
func (s *Server) seed(now time.Time) {
	ago := func(d time.Duration) time.Time { return now.Add(-d).UTC() }
	dev := func(id, name, area, manufacturer, model, sw string) {
		s.devices = append(s.devices, device{id, name, area, manufacturer, model, sw})
	}
	add := func(e *entity) {
		if e.attrs == nil {
			e.attrs = map[string]any{}
		}
		if e.live != nil {
			e.state = e.live(now)
		}
		if e.changed.IsZero() {
			e.changed = ago(time.Duration(hash(e.id)%3600) * time.Second)
		}
		if e.updated.IsZero() || e.updated.Before(e.changed) {
			e.updated = e.changed
		}
		s.order = append(s.order, e.id)
		s.entities[e.id] = e
	}

	// ---- lights ----
	light := func(id, devID, platform, name string, on bool, bri int, modes []string, extra map[string]any) {
		a := map[string]any{"friendly_name": name, "supported_color_modes": modes, "supported_features": 40}
		for _, m := range modes {
			if m == "color_temp" {
				a["min_color_temp_kelvin"], a["max_color_temp_kelvin"] = 2202, 6535
			}
		}
		e := &entity{id: id, device: devID, platform: platform, attrs: a, changed: ago(time.Duration(hash(id)%300+20) * time.Minute)}
		if on {
			e.state = "on"
			a["brightness"] = bri
			for k, v := range extra {
				a[k] = v
			}
			if _, ok := a["color_mode"]; !ok {
				a["color_mode"] = modes[0]
			}
		} else {
			e.state = "off"
			a["brightness"], a["color_mode"] = nil, nil
		}
		add(e)
	}
	dev("dev_lr_ceiling", "Living room ceiling", "living_room", "Signify Netherlands B.V.", "Hue White Ambiance A60", "1.116.3")
	light("light.living_room_ceiling", "dev_lr_ceiling", "hue", "Living room ceiling", true, 178, []string{"color_temp"},
		map[string]any{"color_temp_kelvin": 2700})
	dev("dev_lr_floor", "Floor lamp", "living_room", "Signify Netherlands B.V.", "Hue Go", "1.116.3")
	light("light.living_room_floor_lamp", "dev_lr_floor", "hue", "Floor lamp", true, 140, []string{"color_temp", "hs"},
		map[string]any{"color_mode": "hs", "hs_color": []float64{28.5, 71.2}, "rgb_color": []int{255, 167, 73}})
	dev("dev_kitchen_spots", "Kitchen spots", "kitchen", "IKEA of Sweden", "TRADFRI bulb GU10 WS 400lm", "2.3.094")
	light("light.kitchen_spots", "dev_kitchen_spots", "zha", "Kitchen spots", false, 0, []string{"color_temp"}, nil)
	dev("dev_kitchen_strip", "Cabinet strip", "kitchen", "Nanoleaf", "Essentials Lightstrip", "4.1.3")
	light("light.kitchen_cabinet_strip", "dev_kitchen_strip", "matter", "Cabinet strip", true, 90, []string{"hs"},
		map[string]any{"hs_color": []float64{36, 58}, "rgb_color": []int{255, 196, 107}})
	dev("dev_bed_bedside", "Bedside lamp", "bedroom", "Signify Netherlands B.V.", "Hue Iris", "1.116.3")
	light("light.bedroom_bedside", "dev_bed_bedside", "hue", "Bedside lamp", false, 0, []string{"color_temp", "hs"}, nil)
	dev("dev_office_desk", "Desk lamp", "office", "IKEA of Sweden", "TRADFRI bulb E14 WS 470lm", "2.3.094")
	light("light.office_desk_lamp", "dev_office_desk", "zha", "Desk lamp", true, 255, []string{"color_temp"},
		map[string]any{"color_temp_kelvin": 4000})
	dev("dev_hall_ceiling", "Hallway ceiling", "hallway", "Shelly", "Shelly Dimmer 2", "1.14.1")
	light("light.hallway", "dev_hall_ceiling", "shelly", "Hallway ceiling", false, 0, []string{"brightness"}, nil)
	dev("dev_bath_mirror", "Mirror light", "bathroom", "Shelly", "Shelly Plus 1PM", "1.4.4")
	light("light.bathroom_mirror", "dev_bath_mirror", "shelly", "Mirror light", false, 0, []string{"brightness"}, nil)
	dev("dev_garden_path", "Garden path lights", "garden", "Philips", "Hue Calla", "1.116.3")
	light("light.garden_path", "dev_garden_path", "hue", "Garden path", true, 120, []string{"brightness"}, nil)

	// ---- climate sensors ----
	measure := func(id, devID, platform, name, class, unit string, live func(time.Time) string) {
		add(&entity{id: id, device: devID, platform: platform, live: live, attrs: map[string]any{
			"friendly_name": name, "device_class": class, "unit_of_measurement": unit, "state_class": "measurement",
		}})
	}
	battery := func(id, devID, platform, name string, pct int) {
		add(&entity{id: id, device: devID, platform: platform, category: "diagnostic", state: strconv.Itoa(pct),
			changed: ago(time.Duration(hash(id)%20+2) * time.Hour), attrs: map[string]any{
				"friendly_name": name, "device_class": "battery", "unit_of_measurement": "%", "state_class": "measurement",
			}})
	}
	thermo := map[string]struct {
		name, model string
		bat         int
	}{
		"living_room": {"Living room climate", "Aqara Temperature and Humidity Sensor T1", 88},
		"kitchen":     {"Kitchen climate", "Aqara Temperature and Humidity Sensor T1", 81},
		"bedroom":     {"Bedroom climate", "Aqara Temperature and Humidity Sensor T1", 76},
		"office":      {"Office climate", "Aqara Temperature and Humidity Sensor T1", 93},
		"bathroom":    {"Bathroom climate", "Aqara Temperature and Humidity Sensor T1", 64},
		"garden":      {"Weather station", "Netatmo Outdoor Module", 71},
	}
	for _, a := range areas {
		t, ok := thermo[a.id]
		if !ok {
			continue
		}
		areaID := a.id
		devID := "dev_" + areaID + "_climate"
		platform := "zha"
		if areaID == "garden" {
			platform = "netatmo"
			dev(devID, t.name, areaID, "Netatmo", t.model, "50")
		} else {
			dev(devID, t.name, areaID, "Aqara", t.model, "0.0.0_0025")
		}
		label := a.name
		if areaID == "garden" {
			label = "Outdoor"
		}
		measure("sensor."+areaID+"_temperature", devID, platform, label+" temperature", "temperature", "°C",
			func(at time.Time) string { return f1(roomTemp(areaID, at)) })
		measure("sensor."+areaID+"_humidity", devID, platform, label+" humidity", "humidity", "%",
			func(at time.Time) string { return f0(roomHumidity(areaID, at)) })
		battery("sensor."+areaID+"_climate_battery", devID, platform, t.name+" battery", t.bat)
	}
	dev("dev_office_air", "Office air quality", "office", "IKEA of Sweden", "VINDSTYRKA", "1.0.11")
	measure("sensor.office_co2", "dev_office_air", "zha", "Office CO₂", "carbon_dioxide", "ppm",
		func(at time.Time) string { return f0(co2("office", at)) })
	dev("dev_lr_air", "Living room air", "living_room", "Netatmo", "Healthy Home Coach", "202")
	measure("sensor.living_room_co2", "dev_lr_air", "netatmo", "Living room CO₂", "carbon_dioxide", "ppm",
		func(at time.Time) string { return f0(co2("living_room", at)) })

	// ---- power ----
	dev("dev_grid_meter", "Grid meter", "hallway", "Shelly", "Shelly Pro 3EM", "1.4.4")
	measure("sensor.house_power", "dev_grid_meter", "shelly", "House power", "power", "W",
		func(at time.Time) string { return f0(housePower(at)) })
	add(&entity{id: "sensor.energy_today", device: "dev_grid_meter", platform: "shelly",
		live: func(at time.Time) string { return f2(energyToday(at)) },
		attrs: map[string]any{"friendly_name": "Energy today", "device_class": "energy", "unit_of_measurement": "kWh",
			"state_class": "total_increasing"}})
	dev("dev_washer_plug", "Washing machine plug", "bathroom", "Shelly", "Shelly Plus Plug S", "1.4.4")
	measure("sensor.washing_machine_power", "dev_washer_plug", "shelly", "Washing machine power", "power", "W",
		func(at time.Time) string { return f1(washerPower(at)) })
	add(&entity{id: "switch.washing_machine", device: "dev_washer_plug", platform: "shelly", state: "on",
		changed: ago(19 * 24 * time.Hour), attrs: map[string]any{"friendly_name": "Washing machine", "device_class": "outlet"}})
	dev("dev_desk_plug", "Desk plug", "office", "TP-Link", "Tapo P110", "1.3.1")
	measure("sensor.office_desk_power", "dev_desk_plug", "tplink", "Desk power", "power", "W",
		func(at time.Time) string { return f1(deskPower(at)) })
	add(&entity{id: "switch.office_desk", device: "dev_desk_plug", platform: "tplink", state: "on",
		changed: ago(6 * 24 * time.Hour), attrs: map[string]any{"friendly_name": "Desk plug", "device_class": "outlet"}})
	add(&entity{id: "sensor.office_desk_plug_signal", device: "dev_desk_plug", platform: "tplink", category: "diagnostic",
		state: "-58", attrs: map[string]any{"friendly_name": "Desk plug signal strength", "device_class": "signal_strength",
			"unit_of_measurement": "dBm", "state_class": "measurement"}})
	dev("dev_coffee_plug", "Coffee machine plug", "kitchen", "TP-Link", "Tapo P110", "1.3.1")
	add(&entity{id: "switch.coffee_machine", device: "dev_coffee_plug", platform: "tplink", state: "off",
		changed: ago(3*time.Hour + 12*time.Minute), attrs: map[string]any{"friendly_name": "Coffee machine", "device_class": "outlet"}})
	dev("dev_xmas_plug", "Outdoor plug", "garden", "Shelly", "Shelly Plug S Outdoor", "1.4.4")
	add(&entity{id: "switch.christmas_lights", device: "dev_xmas_plug", platform: "shelly", state: "on",
		changed: ago(2*time.Hour + 5*time.Minute), attrs: map[string]any{"friendly_name": "Christmas lights", "device_class": "outlet", "icon": "mdi:pine-tree"}})

	// ---- climate ----
	climate := func(areaID, name, model string, mode string) {
		devID := "dev_" + areaID + "_trv"
		dev(devID, name, areaID, "Danfoss", model, "1.12")
		target := climateTarget(areaID, now)
		e := &entity{id: "climate." + areaID, device: devID, platform: "zha", state: mode,
			changed: ago(time.Duration(hash(areaID)%40+30) * time.Hour), attrs: map[string]any{
				"friendly_name": name, "hvac_modes": []string{"off", "heat", "auto"},
				"min_temp": 5.0, "max_temp": 30.0, "target_temp_step": 0.5,
				"current_temperature": round(roomTemp(areaID, now), 1), "temperature": target,
				"supported_features": 385, "preset_modes": []string{"none", "eco", "away"}, "preset_mode": "none",
			}}
		climateAction(e)
		add(e)
		battery("sensor."+areaID+"_thermostat_battery", devID, "zha", name+" battery", int(hash(areaID+"trv")%25)+70)
	}
	climate("living_room", "Living room thermostat", "Ally Thermostat", "heat")
	climate("bedroom", "Bedroom thermostat", "Ally Thermostat", "heat")
	climate("office", "Office thermostat", "Ally Thermostat", "auto")
	climate("bathroom", "Bathroom thermostat", "Ally Thermostat", "heat")

	// ---- doors, windows, motion ----
	binary := func(id, devID, name, class string, live func(time.Time) string) {
		add(&entity{id: id, device: devID, platform: "zha", live: live,
			attrs: map[string]any{"friendly_name": name, "device_class": class}})
	}
	dev("dev_front_door", "Front door contact", "hallway", "Aqara", "Door and Window Sensor P2", "1.0.1")
	binary("binary_sensor.front_door", "dev_front_door", "Front door", "door", func(at time.Time) string { return onOff(frontDoor(at)) })
	battery("sensor.front_door_contact_battery", "dev_front_door", "zha", "Front door contact battery", 91)
	for _, w := range []struct{ areaID, name string }{
		{"kitchen", "Kitchen window"}, {"bedroom", "Bedroom window"}, {"bathroom", "Bathroom window"}, {"living_room", "Patio door"},
	} {
		areaID := w.areaID
		devID := "dev_" + areaID + "_window"
		dev(devID, w.name+" contact", areaID, "Aqara", "Door and Window Sensor P2", "1.0.1")
		class := "window"
		id := "binary_sensor." + areaID + "_window"
		if areaID == "living_room" {
			class, id = "door", "binary_sensor.patio_door"
		}
		binary(id, devID, w.name, class, func(at time.Time) string { return onOff(window(areaID, at)) })
	}
	dev("dev_hall_motion", "Hallway motion", "hallway", "Signify Netherlands B.V.", "Hue motion sensor", "2.53.6")
	binary("binary_sensor.hallway_motion", "dev_hall_motion", "Hallway motion", "motion", func(at time.Time) string { return onOff(motion("hallway", at)) })
	battery("sensor.hallway_motion_battery", "dev_hall_motion", "hue", "Hallway motion battery", 84)
	dev("dev_garden_motion", "Garden motion", "garden", "Signify Netherlands B.V.", "Hue outdoor motion sensor", "2.53.6")
	binary("binary_sensor.garden_motion", "dev_garden_motion", "Garden motion", "motion", func(at time.Time) string { return onOff(motion("garden", at)) })
	battery("sensor.garden_motion_battery", "dev_garden_motion", "hue", "Garden motion battery", 17)
	dev("dev_front_lock", "Front door lock", "hallway", "Nuki", "Smart Lock 4.0 Pro", "4.2.8")
	add(&entity{id: "lock.front_door", device: "dev_front_lock", platform: "nuki", state: "locked",
		changed: ago(41 * time.Minute), attrs: map[string]any{"friendly_name": "Front door lock", "supported_features": 1}})

	// ---- covers ----
	cover := func(areaID, name string, pos int) {
		devID := "dev_" + areaID + "_blinds"
		dev(devID, name, areaID, "IKEA of Sweden", "PRAKTLYSING", "24.4.13")
		state := "open"
		if pos == 0 {
			state = "closed"
		}
		add(&entity{id: "cover." + areaID + "_blinds", device: devID, platform: "zha", state: state,
			changed: ago(time.Duration(hash(areaID+"cover")%200+30) * time.Minute), attrs: map[string]any{
				"friendly_name": name, "device_class": "blind", "current_position": pos, "supported_features": 15,
			}})
	}
	cover("living_room", "Living room blinds", 70)
	cover("bedroom", "Bedroom blinds", 0)
	cover("office", "Office blinds", 100)

	// ---- media, vacuum ----
	dev("dev_lr_speaker", "Living room speaker", "living_room", "Sonos", "Era 100", "80.1-55014")
	add(&entity{id: "media_player.living_room", device: "dev_lr_speaker", platform: "sonos", state: "playing",
		changed: ago(26 * time.Minute), attrs: map[string]any{
			"friendly_name": "Living room speaker", "device_class": "speaker", "volume_level": 0.24, "is_volume_muted": false,
			"media_content_type": "music", "media_duration": 241, "media_position": 63,
			"media_position_updated_at": ago(time.Minute).Format(time.RFC3339),
			"media_title":               playlist[0].title, "media_artist": playlist[0].artist, "media_album_name": playlist[0].album,
			"source": "Kitchen radio mix", "source_list": []string{"Kitchen radio mix", "Line-in", "TV"},
			"shuffle": false, "repeat": "all", "supported_features": 4127295,
		}})
	dev("dev_tv", "Living room TV", "living_room", "LG Electronics", "OLED55C3", "33.21.85")
	add(&entity{id: "media_player.living_room_tv", device: "dev_tv", platform: "webostv", state: "off",
		changed: ago(14 * time.Hour), attrs: map[string]any{"friendly_name": "Living room TV", "device_class": "tv",
			"source_list": []string{"HDMI 1", "HDMI 2", "Live TV"}, "supported_features": 24461}})
	dev("dev_vacuum", "Robot vacuum", "hallway", "Roborock", "Qrevo S", "02.10.38")
	add(&entity{id: "vacuum.robot", device: "dev_vacuum", platform: "roborock", state: "docked",
		changed: ago(5*time.Hour + 40*time.Minute), attrs: map[string]any{
			"friendly_name": "Robot vacuum", "battery_level": 100, "battery_icon": "mdi:battery-charging-100",
			"fan_speed": "balanced", "fan_speed_list": []string{"quiet", "balanced", "turbo", "max"},
			"supported_features": 13308,
		}})
	add(&entity{id: "sensor.robot_vacuum_wifi_signal", device: "dev_vacuum", platform: "roborock", category: "diagnostic",
		state: "-61", attrs: map[string]any{"friendly_name": "Robot vacuum Wi-Fi signal", "device_class": "signal_strength",
			"unit_of_measurement": "dBm", "state_class": "measurement"}})
	add(&entity{id: "sensor.robot_vacuum_last_clean_area", device: "dev_vacuum", platform: "roborock", hidden: true,
		state: "58.5", attrs: map[string]any{"friendly_name": "Robot vacuum last clean area", "unit_of_measurement": "m²"}})

	// ---- automations, scripts, scenes ----
	automation := func(obj, name string, on bool, last time.Duration) {
		add(&entity{id: "automation." + obj, platform: "automation", state: onOff(on), changed: ago(9 * 24 * time.Hour),
			updated: ago(last), attrs: map[string]any{"friendly_name": name, "id": fmt.Sprint(1700000000000 + int64(hash(obj)%1e9)),
				"last_triggered": ago(last).Format(time.RFC3339Nano), "mode": "single", "current": 0}})
	}
	automation("hallway_light_on_motion", "Hallway light on motion", true, 18*time.Minute)
	automation("blinds_down_at_sunset", "Blinds down at sunset", true, 20*time.Hour)
	automation("heating_eco_when_away", "Heating eco when away", true, 31*time.Hour)
	automation("notify_washing_machine_done", "Notify when the washing machine is done", true, 7*time.Hour)
	automation("christmas_lights_schedule", "Christmas lights schedule", true, 2*time.Hour+5*time.Minute)
	automation("garden_lights_off_at_midnight", "Garden lights off at midnight", false, 26*24*time.Hour)
	script := func(obj, name, icon string, last time.Duration) {
		add(&entity{id: "script." + obj, platform: "script", state: "off", changed: ago(last), attrs: map[string]any{
			"friendly_name": name, "icon": icon, "last_triggered": ago(last).Format(time.RFC3339Nano), "mode": "single", "current": 0}})
	}
	script("good_night", "Good night", "mdi:weather-night", 15*time.Hour)
	script("leaving_home", "Leaving home", "mdi:exit-run", 9*time.Hour)
	scene := func(obj, name, icon string, members []string, last time.Duration) {
		add(&entity{id: "scene." + obj, platform: "homeassistant", state: ago(last).Format(time.RFC3339Nano), changed: ago(last),
			attrs: map[string]any{"friendly_name": name, "icon": icon, "entity_id": members, "id": fmt.Sprint(1710000000000 + int64(hash(obj)%1e9))}})
	}
	scene("movie_night", "Movie night", "mdi:movie-open", []string{"light.living_room_ceiling", "light.living_room_floor_lamp", "cover.living_room_blinds"}, 2*24*time.Hour)
	scene("cosy_evening", "Cosy evening", "mdi:candle", []string{"light.living_room_floor_lamp", "light.kitchen_cabinet_strip"}, 3*time.Hour)
	scene("bright_office", "Bright office", "mdi:white-balance-sunny", []string{"light.office_desk_lamp", "cover.office_blinds"}, 6*time.Hour)

	// ---- house-wide ----
	add(&entity{id: "sun.sun", platform: "sun", live: func(at time.Time) string {
		if sunUp(at) {
			return "above_horizon"
		}
		return "below_horizon"
	}, attrs: map[string]any{"friendly_name": "Sun"}})
	add(&entity{id: "weather.home", platform: "met", state: "cloudy", attrs: map[string]any{
		"friendly_name": "Home", "temperature": round(roomTemp("garden", now), 1), "temperature_unit": "°C",
		"humidity": round(roomHumidity("garden", now), 0), "pressure": 1017.8, "pressure_unit": "hPa",
		"wind_bearing": 238.1, "wind_speed": 12.6, "wind_speed_unit": "km/h", "visibility_unit": "km",
		"precipitation_unit": "mm", "cloud_coverage": 82, "attribution": "Weather forecast from met.no, delivered by the Norwegian Meteorological Institute.",
		"supported_features": 3,
	}})
	person := func(obj, name, state string, d time.Duration) {
		add(&entity{id: "person." + obj, platform: "person", state: state, changed: ago(d),
			attrs: map[string]any{"friendly_name": name, "source": "device_tracker." + obj + "_phone"}})
	}
	person("alex", "Alex", "home", 3*time.Hour+40*time.Minute)
	person("sam", "Sam", "not_home", 5*time.Hour+10*time.Minute)
}

type track struct{ title, artist, album string }

var playlist = []track{
	{"Northern Lights", "The Quiet Rooms", "Low Sun"},
	{"Paper Boats", "Mira Vale", "Harbour Songs"},
	{"Late Tram", "Kettle & Ash", "City at Rest"},
	{"Snowfield", "The Quiet Rooms", "Low Sun"},
}

// climateAction derives hvac_action from mode, current, and target.
func climateAction(e *entity) {
	cur, _ := e.attrs["current_temperature"].(float64)
	target, _ := e.attrs["temperature"].(float64)
	switch {
	case e.state == "off":
		e.attrs["hvac_action"] = "off"
	case cur < target-0.2:
		e.attrs["hvac_action"] = "heating"
	default:
		e.attrs["hvac_action"] = "idle"
	}
}
