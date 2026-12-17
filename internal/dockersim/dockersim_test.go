package dockersim

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/volume"
	dockerclient "github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
)

// TestSDKClient drives the sim with the same SDK client the driver uses.
func TestSDKClient(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sock := filepath.Join(t.TempDir(), "d.sock")
	if err := New(Ops()).Serve(ctx, sock); err != nil {
		t.Fatal(err)
	}
	cli, err := dockerclient.NewClientWithOpts(dockerclient.WithHost("unix://"+sock), dockerclient.WithAPIVersionNegotiation())
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	if _, err := cli.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	info, err := cli.Info(ctx)
	if err != nil || info.Name != "docker-ops" || info.Containers != 7 {
		t.Fatalf("info %+v %v", info, err)
	}
	if v, err := cli.ServerVersion(ctx); err != nil || v.Version != EngineVersion {
		t.Fatalf("version %+v %v", v, err)
	}
	all, err := cli.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil || len(all) != 7 {
		t.Fatalf("list %d %v", len(all), err)
	}
	var z2m types.Container
	for _, c := range all {
		if c.Names[0] == "/zigbee2mqtt" {
			z2m = c
		}
	}
	if z2m.State != "restarting" || !strings.HasPrefix(z2m.Status, "Restarting (1)") {
		t.Fatalf("zigbee2mqtt %q %q", z2m.State, z2m.Status)
	}
	inspect, err := cli.ContainerInspect(ctx, "grafana")
	if err != nil || inspect.Config.Image != "grafana/grafana:11.3.1" || !inspect.State.Running {
		t.Fatalf("inspect %v", err)
	}
	stats, err := cli.ContainerStats(ctx, inspect.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	var payload types.StatsJSON
	if err := json.NewDecoder(stats.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	stats.Body.Close()
	cpu := float64(payload.CPUStats.CPUUsage.TotalUsage-payload.PreCPUStats.CPUUsage.TotalUsage) /
		float64(payload.CPUStats.SystemUsage-payload.PreCPUStats.SystemUsage)
	if cpu <= 0 || cpu > 0.1 || payload.MemoryStats.Usage == 0 || payload.MemoryStats.Limit == 0 {
		t.Fatalf("stats cpu=%v mem=%d/%d", cpu, payload.MemoryStats.Usage, payload.MemoryStats.Limit)
	}
	logs, err := cli.ContainerLogs(ctx, "zigbee2mqtt", container.LogsOptions{ShowStdout: true, ShowStderr: true, Tail: "3"})
	if err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &errs, logs); err != nil {
		t.Fatal(err)
	}
	logs.Close()
	if lines := strings.Count(out.String()+errs.String(), "\n"); lines != 3 || !strings.Contains(errs.String(), "ttyUSB0") {
		t.Fatalf("logs %q / %q", out.String(), errs.String())
	}
	images, err := cli.ImageList(ctx, image.ListOptions{})
	if err != nil || len(images) < 7 {
		t.Fatalf("images %d %v", len(images), err)
	}
	vols, err := cli.VolumeList(ctx, volume.ListOptions{})
	if err != nil || len(vols.Volumes) == 0 {
		t.Fatalf("volumes %v", err)
	}
	nets, err := cli.NetworkList(ctx, types.NetworkListOptions{})
	if err != nil || len(nets) != 6 {
		t.Fatalf("networks %d %v", len(nets), err)
	}
	dist, err := cli.DistributionInspect(ctx, "grafana/grafana:11.3.1", "")
	if err != nil || dist.Descriptor.Digest == "" {
		t.Fatalf("distribution %v", err)
	}
	if err := cli.ContainerRestart(ctx, "grafana", container.StopOptions{}); err == nil {
		t.Fatal("a write went through")
	}
}
