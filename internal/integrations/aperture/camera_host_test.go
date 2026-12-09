package aperture

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCameraHostDropsCredentials(t *testing.T) {
	var cams []Camera
	raw := `[{"id":"a","name":"Cam","vendor":"reolink","rtspMainUrl":"rtsp://admin:SECRET@10.0.30.5:554/stream1","rtspSubUrl":"rtsp://admin:SECRET@10.0.30.5:554/stream2"},{"id":"b"}]`
	if err := json.Unmarshal([]byte(raw), &cams); err != nil {
		t.Fatal(err)
	}
	if cams[0].Host != "10.0.30.5" || cams[0].Vendor != "reolink" || cams[0].Name != "Cam" {
		t.Fatalf("decoded %+v", cams[0])
	}
	if cams[1].Host != "" {
		t.Fatalf("host without a link: %q", cams[1].Host)
	}
	out, _ := json.Marshal(cams)
	if strings.Contains(string(out), "SECRET") || strings.Contains(string(out), "rtsp") {
		t.Fatalf("credentials survived: %s", out)
	}
}
