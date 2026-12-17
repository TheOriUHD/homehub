package hasssim

// Lovelace: the default dashboard (no url_path) plus a stored "Security"
// dashboard, and one auto-generated "Tablet" dashboard with no stored config
// (lovelace/config answers config_not_found, as Home Assistant does). Some
// entities (diagnostics, the sun, a few automations) are deliberately on no
// dashboard, so "used" filtering has something to filter.

var dashboards = []map[string]any{
	{"id": "dashboard_security", "url_path": "dashboard-security", "title": "Security", "icon": "mdi:shield-home",
		"mode": "storage", "require_admin": false, "show_in_sidebar": true},
	{"id": "dashboard_tablet", "url_path": "dashboard-tablet", "title": "Tablet", "icon": "mdi:tablet",
		"mode": "storage", "require_admin": false, "show_in_sidebar": true},
}

func areaCard(area string, entities ...any) map[string]any {
	return map[string]any{"type": "entities", "title": area, "state_color": true, "entities": entities}
}

func row(id, name string) map[string]any { return map[string]any{"entity": id, "name": name} }

func graph(id, name string) map[string]any {
	return map[string]any{"type": "sensor", "entity": id, "name": name, "graph": "line", "hours_to_show": 24, "detail": 2}
}

var dashboardConfigs = map[string]any{
	"": map[string]any{
		"title": "Maple Lane",
		"views": []any{
			map[string]any{"title": "Home", "path": "home", "icon": "mdi:home", "type": "sections", "max_columns": 4,
				"badges": []any{"person.alex", "person.sam", "weather.home"},
				"sections": []any{
					map[string]any{"type": "grid", "cards": []any{
						map[string]any{"type": "heading", "heading": "Living room"},
						map[string]any{"type": "thermostat", "entity": "climate.living_room"},
						map[string]any{"type": "tile", "entity": "light.living_room_ceiling"},
						map[string]any{"type": "tile", "entity": "light.living_room_floor_lamp", "features": []any{map[string]any{"type": "light-brightness"}}},
						map[string]any{"type": "tile", "entity": "cover.living_room_blinds", "features": []any{map[string]any{"type": "cover-position"}}},
						map[string]any{"type": "media-control", "entity": "media_player.living_room"},
						map[string]any{"type": "tile", "entity": "media_player.living_room_tv"},
						areaCard("Climate", "sensor.living_room_temperature", "sensor.living_room_humidity", "sensor.living_room_co2"),
					}},
					map[string]any{"type": "grid", "cards": []any{
						map[string]any{"type": "heading", "heading": "Kitchen"},
						map[string]any{"type": "tile", "entity": "light.kitchen_spots"},
						map[string]any{"type": "tile", "entity": "light.kitchen_cabinet_strip"},
						map[string]any{"type": "button", "entity": "switch.coffee_machine", "tap_action": map[string]any{"action": "toggle"}},
						areaCard("Climate", "sensor.kitchen_temperature", "sensor.kitchen_humidity", "binary_sensor.kitchen_window"),
					}},
					map[string]any{"type": "grid", "cards": []any{
						map[string]any{"type": "heading", "heading": "Bedroom"},
						map[string]any{"type": "thermostat", "entity": "climate.bedroom"},
						map[string]any{"type": "tile", "entity": "light.bedroom_bedside"},
						map[string]any{"type": "tile", "entity": "cover.bedroom_blinds"},
						areaCard("Climate", "sensor.bedroom_temperature", "sensor.bedroom_humidity", "binary_sensor.bedroom_window"),
					}},
					map[string]any{"type": "grid", "cards": []any{
						map[string]any{"type": "heading", "heading": "Office"},
						map[string]any{"type": "thermostat", "entity": "climate.office"},
						map[string]any{"type": "tile", "entity": "light.office_desk_lamp"},
						map[string]any{"type": "tile", "entity": "cover.office_blinds"},
						map[string]any{"type": "tile", "entity": "switch.office_desk"},
						graph("sensor.office_co2", "CO₂"),
						areaCard("Climate", "sensor.office_temperature", "sensor.office_humidity", row("sensor.office_desk_power", "Desk")),
					}},
					map[string]any{"type": "grid", "cards": []any{
						map[string]any{"type": "heading", "heading": "Bathroom"},
						map[string]any{"type": "thermostat", "entity": "climate.bathroom"},
						map[string]any{"type": "tile", "entity": "light.bathroom_mirror"},
						areaCard("Climate", "sensor.bathroom_temperature", "sensor.bathroom_humidity", "binary_sensor.bathroom_window",
							row("sensor.washing_machine_power", "Washing machine")),
					}},
					map[string]any{"type": "grid", "cards": []any{
						map[string]any{"type": "heading", "heading": "Hallway & garden"},
						map[string]any{"type": "tile", "entity": "light.hallway"},
						map[string]any{"type": "tile", "entity": "light.garden_path"},
						map[string]any{"type": "tile", "entity": "switch.christmas_lights"},
						map[string]any{"type": "tile", "entity": "vacuum.robot", "features": []any{map[string]any{"type": "vacuum-commands", "commands": []any{"start_pause", "return_home"}}}},
						areaCard("Outdoor", "sensor.garden_temperature", "sensor.garden_humidity", "binary_sensor.garden_motion"),
					}},
				}},
			map[string]any{"title": "Energy", "path": "energy", "icon": "mdi:lightning-bolt", "cards": []any{
				graph("sensor.house_power", "House"),
				map[string]any{"type": "statistic", "entity": "sensor.energy_today", "period": map[string]any{"calendar": map[string]any{"period": "day"}}, "stat_type": "change"},
				map[string]any{"type": "history-graph", "title": "Big consumers", "hours_to_show": 24, "entities": []any{
					"sensor.washing_machine_power", "sensor.office_desk_power"}},
			}},
			map[string]any{"title": "Routines", "path": "routines", "icon": "mdi:robot", "cards": []any{
				map[string]any{"type": "entities", "title": "Automations", "entities": []any{
					"automation.hallway_light_on_motion", "automation.blinds_down_at_sunset",
					"automation.christmas_lights_schedule", "automation.notify_washing_machine_done"}},
				map[string]any{"type": "entities", "title": "Scripts", "entities": []any{"script.good_night", "script.leaving_home"}},
				map[string]any{"type": "horizontal-stack", "cards": []any{
					map[string]any{"type": "button", "entity": "scene.movie_night", "tap_action": map[string]any{"action": "perform-action", "perform_action": "scene.turn_on", "target": map[string]any{"entity_id": "scene.movie_night"}}},
					map[string]any{"type": "button", "entity": "scene.cosy_evening"},
					map[string]any{"type": "button", "entity": "scene.bright_office"},
				}},
			}},
		},
	},
	"dashboard-security": map[string]any{
		"title": "Security",
		"views": []any{map[string]any{"title": "Doors & motion", "path": "security", "cards": []any{
			map[string]any{"type": "tile", "entity": "lock.front_door"},
			map[string]any{"type": "glance", "title": "Openings", "entities": []any{
				"binary_sensor.front_door", "binary_sensor.patio_door", "binary_sensor.kitchen_window",
				"binary_sensor.bedroom_window", "binary_sensor.bathroom_window"}},
			map[string]any{"type": "glance", "title": "Motion", "entities": []any{"binary_sensor.hallway_motion", "binary_sensor.garden_motion"}},
			map[string]any{"type": "entities", "title": "Batteries", "entities": []any{
				"sensor.front_door_contact_battery", "sensor.hallway_motion_battery", "sensor.garden_motion_battery"}},
			map[string]any{"type": "entities", "entities": []any{"automation.heating_eco_when_away", "script.leaving_home"}},
		}}},
	},
}
