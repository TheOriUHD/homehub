package homeassistant

import (
	"encoding/json"
	"sort"
	"testing"
)

func TestWalkEntityIDsFindsEveryCardShape(t *testing.T) {
	var cfg any
	_ = json.Unmarshal([]byte(`{"views":[{"cards":[
		{"type":"entities","entities":["light.kitchen",{"entity":"sensor.temp","name":"T"}]},
		{"type":"picture-glance","camera_image":"camera.door","tap_action":{"action":"navigate","navigation_path":"/x.y"}},
		{"type":"markdown","content":"Hello world. not.an_entity"}
	]}]}`), &cfg)
	var got []string
	walkEntityIDs(cfg, func(id string) { got = append(got, id) })
	sort.Strings(got)
	want := []string{"camera.door", "light.kitchen", "sensor.temp"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
