package hasssim_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/hasssim"
	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/homeassistant"
)

// open connects the real driver to a fresh simulator.
func open(t *testing.T) (*hasssim.Server, *homeassistant.Conn, *httptest.Server, func() []string) {
	t.Helper()
	sim := hasssim.New()
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	var mu sync.Mutex
	var events []string
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	inst := integration.Instance{ID: uuid.New(), Type: homeassistant.TypeID, Name: "HA", Config: map[string]any{"host": srv.URL}}
	conn, err := homeassistant.Driver{}.Open(ctx, inst, integration.Deps{
		Secret: func(context.Context, string) (string, error) { return hasssim.Token, nil },
		Publish: func(event string, data any) {
			mu.Lock()
			defer mu.Unlock()
			if e, ok := data.(homeassistant.Entity); ok {
				events = append(events, event+":"+e.EntityID+"="+e.State)
			} else {
				events = append(events, event)
			}
		},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(conn.Close)
	return sim, conn.(*homeassistant.Conn), srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), events...)
	}
}

func TestDriverTestAndAuth(t *testing.T) {
	srv := httptest.NewServer(hasssim.New())
	defer srv.Close()
	ctx := context.Background()
	res := homeassistant.Driver{}.Test(ctx, map[string]any{"host": srv.URL}, map[string]string{"token": hasssim.Token})
	if !res.OK || !strings.Contains(res.Message, hasssim.LocationName) {
		t.Fatalf("test: %+v", res)
	}
	if res := (homeassistant.Driver{}).Test(ctx, map[string]any{"host": srv.URL}, map[string]string{"token": "nope"}); res.OK {
		t.Fatal("a wrong token was accepted")
	}
}

func TestDriverSeesTheHome(t *testing.T) {
	_, conn, _, _ := open(t)
	if info := conn.Info(); info.Version != hasssim.Version || info.TimeZone != "Europe/Berlin" {
		t.Fatalf("info = %+v", info)
	}
	if n := len(conn.Areas()); n != 7 {
		t.Fatalf("areas = %d, want 7", n)
	}
	entities := conn.Entities()
	byID := map[string]homeassistant.Entity{}
	domains := map[string]int{}
	for _, e := range entities {
		byID[e.EntityID] = e
		domains[e.Domain]++
	}
	for _, d := range []string{"light", "climate", "sensor", "binary_sensor", "switch", "media_player", "vacuum", "cover", "automation", "script", "scene", "lock"} {
		if domains[d] == 0 {
			t.Errorf("no %s entities", d)
		}
	}
	if _, ok := byID["sensor.robot_vacuum_last_clean_area"]; ok {
		t.Error("a hidden entity is listed")
	}
	if e := byID["sensor.kitchen_temperature"]; e.AreaID != "kitchen" || e.Name != "Kitchen temperature" {
		t.Errorf("kitchen temperature = %+v", e)
	}
	if e := byID["sensor.robot_vacuum_wifi_signal"]; e.Category != "diagnostic" {
		t.Errorf("wifi signal category = %q", e.Category)
	}

	used, err := conn.DashboardEntities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := used["binary_sensor.front_door"]; len(got) != 1 || got[0] != "Security" {
		t.Errorf("front door boards = %v", got)
	}
	if got := used["climate.living_room"]; len(got) != 1 || got[0] != "Overview" {
		t.Errorf("living room boards = %v", got)
	}
	if _, ok := used["sensor.robot_vacuum_wifi_signal"]; ok {
		t.Error("a diagnostic entity is on a dashboard")
	}
	if len(used) < 40 || len(used) >= len(entities) {
		t.Errorf("%d of %d entities on dashboards", len(used), len(entities))
	}
}

// The backfilled history must use the same series the live collector writes.
func TestSamplesMatchCollect(t *testing.T) {
	sim, conn, _, _ := open(t)
	live, err := conn.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	past := map[string]float64{}
	for _, s := range sim.Samples(now.Add(-2*time.Minute), now, time.Minute) {
		obj := strings.Replace(s.EntityID, ".", "/", 1)
		past[obj+"|"+s.Metric+"|"+s.Unit] = s.Value
	}
	if len(live) == 0 {
		t.Fatal("collect returned nothing")
	}
	for _, s := range live {
		key := strings.SplitN(s.Resource, "/", 3)[2] + "|" + s.Metric + "|" + s.Unit
		if _, ok := past[key]; !ok {
			t.Errorf("live series %s has no backfill", key)
		}
	}
	if len(past) != len(live) {
		t.Errorf("backfill has %d series, live has %d", len(past), len(live))
	}
}

func TestServicesChangeStateAndPush(t *testing.T) {
	_, conn, _, events := open(t)
	ctx := context.Background()
	if err := conn.CallService(ctx, "light", "turn_on", "light.kitchen_spots", map[string]any{"brightness_pct": 50.0}); err != nil {
		t.Fatal(err)
	}
	if err := conn.CallService(ctx, "climate", "set_temperature", "climate.bedroom", map[string]any{"temperature": 20.5}); err != nil {
		t.Fatal(err)
	}
	if err := conn.CallService(ctx, "cover", "set_cover_position", "cover.bedroom_blinds", map[string]any{"position": 40.0}); err != nil {
		t.Fatal(err)
	}
	if err := conn.CallService(ctx, "light", "explode", "light.kitchen_spots", nil); err == nil {
		t.Fatal("an unknown service succeeded")
	}
	if err := conn.CallService(ctx, "climate", "set_temperature", "climate.bedroom", map[string]any{"temperature": "warm"}); err == nil {
		t.Fatal("bad service data succeeded")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		l, _ := conn.Entity("light.kitchen_spots")
		c, _ := conn.Entity("climate.bedroom")
		b, _ := conn.Entity("cover.bedroom_blinds")
		if l.State == "on" && l.Attributes["brightness"] == 128.0 && c.Attributes["temperature"] == 20.5 &&
			b.State == "open" && b.Attributes["current_position"] == 40.0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("state not pushed: light=%v %v climate=%v cover=%v %v (events %v)",
				l.State, l.Attributes["brightness"], c.Attributes["temperature"], b.State, b.Attributes["current_position"], events())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestTickPushesSensorDrift(t *testing.T) {
	sim, conn, _, events := open(t)
	before, _ := conn.Entity("sensor.house_power")
	// An hour later the house draws something else.
	sim.Tick(time.Now().Add(time.Hour + 7*time.Minute))
	deadline := time.Now().Add(3 * time.Second)
	for {
		after, _ := conn.Entity("sensor.house_power")
		if after.State != before.State {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no drift pushed (events %v)", events())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRecorderCommands(t *testing.T) {
	_, _, srv, _ := open(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/websocket", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(websocket.StatusNormalClosure, "")
	read := func() map[string]json.RawMessage {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]json.RawMessage
		_ = json.Unmarshal(data, &m)
		return m
	}
	write := func(v any) {
		raw, _ := json.Marshal(v)
		if err := c.Write(ctx, websocket.MessageText, raw); err != nil {
			t.Fatal(err)
		}
	}
	read()
	write(map[string]any{"type": "auth", "access_token": hasssim.Token})
	read()
	start := time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	write(map[string]any{"id": 1, "type": "history/history_during_period", "start_time": start,
		"entity_ids": []string{"binary_sensor.hallway_motion", "light.living_room_ceiling"}, "minimal_response": true})
	var hist map[string][]map[string]any
	_ = json.Unmarshal(read()["result"], &hist)
	if len(hist["binary_sensor.hallway_motion"]) < 10 || len(hist["light.living_room_ceiling"]) != 1 {
		t.Fatalf("history rows: motion %d, light %d", len(hist["binary_sensor.hallway_motion"]), len(hist["light.living_room_ceiling"]))
	}
	write(map[string]any{"id": 2, "type": "recorder/statistics_during_period", "start_time": start, "period": "hour",
		"statistic_ids": []string{"sensor.office_co2", "sensor.energy_today"}})
	var stats map[string][]map[string]any
	_ = json.Unmarshal(read()["result"], &stats)
	if n := len(stats["sensor.office_co2"]); n < 24 || n > 25 {
		t.Fatalf("co2 hours = %d", n)
	}
	if stats["sensor.office_co2"][0]["mean"] == nil || stats["sensor.energy_today"][0]["sum"] == nil {
		t.Fatalf("stat rows %v / %v", stats["sensor.office_co2"][0], stats["sensor.energy_today"][0])
	}
	write(map[string]any{"id": 3, "type": "frontend/get_themes"})
	if m := read(); string(m["success"]) != "false" {
		t.Fatalf("unknown command answered %s", m["success"])
	}
}
