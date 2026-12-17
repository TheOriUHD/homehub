// Package dockersim is an in-memory Docker Engine API used by the demo to
// show Docker hosts without a daemon. It answers the read calls the docker
// driver and its API handlers make through the official SDK client — /_ping
// with the API-Version header the client negotiates from, /version, /info,
// the container list/inspect/stats/logs routes, images, volumes, networks,
// distribution inspect and a held-open /events stream — under both the bare
// and the /v1.xx-prefixed paths. Everything that would change the host is
// refused with Docker's own {"message": ...} error shape.
package dockersim

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// APIVersion is what the fake daemon speaks; the SDK negotiates down to
	// its own maximum.
	APIVersion    = "1.47"
	EngineVersion = "27.3.1"
)

// Port is one published or exposed container port.
type Port struct {
	Private, Public int
	Type            string // tcp | udp
}

// Mount is one container mount: a named volume or a bind mount.
type Mount struct {
	Volume string // named volume; empty for a bind mount
	Source string // host path for a bind mount
	Dest   string
	RO     bool
}

// Container is one simulated container.
type Container struct {
	Name     string
	Image    string // reference, e.g. "jellyfin/jellyfin:10.10.3"
	Project  string // compose project; empty for a plain `docker run`
	Service  string
	Cmd      []string
	Entry    []string
	Env      []string
	Ports    []Port
	Mounts   []Mount
	Networks []string
	Restart  string // restart policy
	// State is running, restarting or exited.
	State    string
	ExitCode int
	Healthy  bool          // reports a passing healthcheck
	Up       time.Duration // how long it has been running at sim start
	CPU      float64       // typical share of the whole host, 0..1
	MemMB    float64
	MemLimMB float64 // 0 = no limit (the host's memory)
	// Logs is the history `docker logs` shows; Live lines are appended
	// while a log stream follows. "{ts}" is replaced by a timestamp in
	// TSLayout (RFC 3339 when empty).
	Logs     []string
	Live     []string
	TSLayout string
}

// Network is one user-defined network (bridge, host and none always exist).
type Network struct {
	Name, Subnet string
	External     bool // created outside compose
}

// Host is one simulated Docker host.
type Host struct {
	Name       string
	OS         string
	Kernel     string
	NCPU       int
	MemGB      float64
	Containers []Container
	Networks   []Network
	// ExtraImages are present but used by no container (old tags, a
	// dangling layer: "<none>").
	ExtraImages []string
	// ExtraVolumes are present but mounted by no container.
	ExtraVolumes []string
}

// Sim serves one host.
type Sim struct {
	host    Host
	start   time.Time
	ids     map[string]string // container name → id
	netIDs  map[string]string
	ips     map[string]map[string]string // container → network → ip
	created time.Time
}

// New builds a host's simulator. Times are anchored at the call.
func New(h Host) *Sim {
	s := &Sim{host: h, start: time.Now(), ids: map[string]string{}, netIDs: map[string]string{}, ips: map[string]map[string]string{}}
	s.created = s.start.Add(-412 * 24 * time.Hour)
	for _, c := range h.Containers {
		s.ids[c.Name] = hash(h.Name + "/container/" + c.Name)
	}
	for _, n := range s.allNetworks() {
		s.netIDs[n.Name] = hash(h.Name + "/network/" + n.Name)[:64]
	}
	next := map[string]int{}
	for _, c := range h.Containers {
		s.ips[c.Name] = map[string]string{}
		for _, n := range c.Networks {
			subnet := s.subnet(n)
			if subnet == "" {
				continue
			}
			next[n]++
			base := strings.TrimSuffix(strings.SplitN(subnet, "/", 2)[0], ".0")
			s.ips[c.Name][n] = fmt.Sprintf("%s.%d", base, 1+next[n])
		}
	}
	return s
}

// Serve listens on a unix socket at path until ctx ends.
func (s *Sim) Serve(ctx context.Context, path string) error {
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	return nil
}

func (s *Sim) allNetworks() []Network {
	out := []Network{{Name: "bridge", Subnet: "172.17.0.0/16"}, {Name: "host"}, {Name: "none"}}
	return append(out, s.host.Networks...)
}

func (s *Sim) subnet(name string) string {
	for _, n := range s.allNetworks() {
		if n.Name == name {
			return n.Subnet
		}
	}
	return ""
}

func hash(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:])
}

// newerUpstream are the tags whose registry digest has moved on, so an
// update check finds something.
var newerUpstream = map[string]bool{"jellyfin/jellyfin:10.10.3": true, "gitea/gitea:1.22.4": true}

func imageID(ref string) string { return "sha256:" + hash("image/"+ref) }

func digest(ref string) string { return "sha256:" + hash("digest/"+ref) }

// noise is a deterministic value in [-1, 1] for a seed and a time slot.
func noise(seed string, slot int64) float64 {
	sum := sha256.Sum256([]byte(seed + "/" + strconv.FormatInt(slot, 10)))
	return float64(binary.BigEndian.Uint16(sum[:2]))/32767.5 - 1
}

// ---- HTTP -------------------------------------------------------------------

var versionPrefix = regexp.MustCompile(`^/v[0-9]+\.[0-9]+`)

func (s *Sim) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := versionPrefix.ReplaceAllString(r.URL.Path, "")
	w.Header().Set("Api-Version", APIVersion)
	w.Header().Set("Server", "Docker/"+EngineVersion+" (linux)")
	w.Header().Set("Ostype", "linux")
	if path == "/_ping" {
		w.Header().Set("Docker-Experimental", "false")
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write([]byte("OK"))
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		s.fail(w, http.StatusForbidden, "this is a read-only demo host: nothing on it can be changed")
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case path == "/version":
		s.reply(w, s.version())
	case path == "/info":
		s.reply(w, s.info())
	case path == "/events":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	case path == "/containers/json":
		all := r.URL.Query().Get("all")
		s.reply(w, s.containerList(all == "1" || all == "true"))
	case len(parts) == 3 && parts[0] == "containers":
		c, ok := s.find(parts[1])
		if !ok {
			s.fail(w, http.StatusNotFound, "No such container: "+parts[1])
			return
		}
		switch parts[2] {
		case "json":
			s.reply(w, s.inspect(c))
		case "stats":
			s.reply(w, s.stats(c))
		case "logs":
			s.logs(w, r, c)
		default:
			s.fail(w, http.StatusNotFound, "page not found")
		}
	case path == "/images/json":
		s.reply(w, s.images())
	case path == "/volumes":
		s.reply(w, s.volumes())
	case path == "/networks":
		s.reply(w, s.networks())
	case len(parts) >= 3 && parts[0] == "distribution" && parts[len(parts)-1] == "json":
		ref := strings.Join(parts[1:len(parts)-1], "/")
		remote := digest(ref)
		if newerUpstream[ref] {
			remote = digest(ref + "/next")
		}
		s.reply(w, map[string]any{
			"Descriptor": map[string]any{
				"mediaType": "application/vnd.oci.image.index.v1+json",
				"digest":    remote, "size": 1609,
			},
			"Platforms": []any{map[string]any{"architecture": "amd64", "os": "linux"}},
		})
	default:
		s.fail(w, http.StatusNotFound, "page not found")
	}
}

func (s *Sim) reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Sim) fail(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": msg})
}

func (s *Sim) find(ref string) (*Container, bool) {
	for i := range s.host.Containers {
		c := &s.host.Containers[i]
		id := s.ids[c.Name]
		if c.Name == ref || strings.TrimPrefix(ref, "/") == c.Name || id == ref || (len(ref) >= 6 && strings.HasPrefix(id, ref)) {
			return c, true
		}
	}
	return nil, false
}

// ---- system -----------------------------------------------------------------

func (s *Sim) version() map[string]any {
	return map[string]any{
		"Platform": map[string]any{"Name": "Docker Engine - Community"},
		"Components": []any{
			map[string]any{"Name": "Engine", "Version": EngineVersion, "Details": map[string]any{"ApiVersion": APIVersion, "MinAPIVersion": "1.24", "Os": "linux", "Arch": "amd64"}},
			map[string]any{"Name": "containerd", "Version": "1.7.23"},
			map[string]any{"Name": "runc", "Version": "1.1.14"},
		},
		"Version": EngineVersion, "ApiVersion": APIVersion, "MinAPIVersion": "1.24",
		"GitCommit": "41ca978", "GoVersion": "go1.22.7", "Os": "linux", "Arch": "amd64",
		"KernelVersion": s.host.Kernel, "BuildTime": "2024-10-28T09:37:12.000000000+00:00",
	}
}

func (s *Sim) info() map[string]any {
	running, stopped := 0, 0
	for _, c := range s.host.Containers {
		if c.State == "exited" {
			stopped++
		} else {
			running++
		}
	}
	return map[string]any{
		"ID":                hash(s.host.Name)[:36],
		"Name":              s.host.Name,
		"Containers":        len(s.host.Containers),
		"ContainersRunning": running, "ContainersPaused": 0, "ContainersStopped": stopped,
		"Images":          len(s.images()),
		"Driver":          "overlay2",
		"DockerRootDir":   "/var/lib/docker",
		"OperatingSystem": s.host.OS, "OSType": "linux", "OSVersion": "12",
		"Architecture": "x86_64", "KernelVersion": s.host.Kernel,
		"NCPU": s.host.NCPU, "MemTotal": int64(s.host.MemGB * (1 << 30)),
		"ServerVersion": EngineVersion,
		"CgroupDriver":  "systemd", "CgroupVersion": "2",
		"LoggingDriver": "json-file",
		"SystemTime":    time.Now().Format(time.RFC3339Nano),
		"Swarm":         map[string]any{"LocalNodeState": "inactive"},
	}
}

// ---- containers -------------------------------------------------------------

func (s *Sim) labels(c *Container) map[string]string {
	l := map[string]string{}
	if c.Project != "" {
		svc := c.Service
		if svc == "" {
			svc = c.Name
		}
		l["com.docker.compose.project"] = c.Project
		l["com.docker.compose.service"] = svc
		l["com.docker.compose.container-number"] = "1"
		l["com.docker.compose.oneoff"] = "False"
		l["com.docker.compose.version"] = "2.29.7"
		l["com.docker.compose.project.working_dir"] = "/opt/stacks/" + c.Project
		l["com.docker.compose.project.config_files"] = "/opt/stacks/" + c.Project + "/compose.yaml"
	}
	return l
}

func (s *Sim) startedAt(c *Container) time.Time { return s.start.Add(-c.Up) }

func (s *Sim) createdAt(c *Container) time.Time {
	return s.startedAt(c).Add(-time.Duration(len(c.Name)) * time.Hour)
}

func (s *Sim) status(c *Container) string {
	now := time.Now()
	switch c.State {
	case "restarting":
		// A crash loop: the backoff makes the last exit a few seconds ago.
		ago := 2 + int(now.Unix()%25)
		return fmt.Sprintf("Restarting (%d) %d seconds ago", c.ExitCode, ago)
	case "exited":
		return fmt.Sprintf("Exited (%d) %s ago", c.ExitCode, human(now.Sub(s.startedAt(c))))
	}
	out := "Up " + human(now.Sub(s.startedAt(c)))
	if c.Healthy {
		out += " (healthy)"
	}
	return out
}

// human mirrors docker's go-units HumanDuration.
func human(d time.Duration) string {
	switch secs := int(d.Seconds()); {
	case secs < 1:
		return "Less than a second"
	case secs == 1:
		return "1 second"
	case secs < 60:
		return fmt.Sprintf("%d seconds", secs)
	}
	switch mins := int(d.Minutes()); {
	case mins == 1:
		return "About a minute"
	case mins < 60:
		return fmt.Sprintf("%d minutes", mins)
	}
	switch hours := int(math.Round(d.Hours())); {
	case hours == 1:
		return "About an hour"
	case hours < 48:
		return fmt.Sprintf("%d hours", hours)
	case hours < 24*7*2:
		return fmt.Sprintf("%d days", hours/24)
	case hours < 24*30*2:
		return fmt.Sprintf("%d weeks", hours/24/7)
	case hours < 24*365*2:
		return fmt.Sprintf("%d months", hours/24/30)
	default:
		return fmt.Sprintf("%d years", int(d.Hours())/24/365)
	}
}

func (s *Sim) ports(c *Container) []any {
	out := []any{}
	for _, p := range c.Ports {
		typ := p.Type
		if typ == "" {
			typ = "tcp"
		}
		if p.Public == 0 {
			out = append(out, map[string]any{"PrivatePort": p.Private, "Type": typ})
			continue
		}
		out = append(out,
			map[string]any{"IP": "0.0.0.0", "PrivatePort": p.Private, "PublicPort": p.Public, "Type": typ},
			map[string]any{"IP": "::", "PrivatePort": p.Private, "PublicPort": p.Public, "Type": typ})
	}
	return out
}

func (s *Sim) mounts(c *Container) []any {
	out := []any{}
	for _, m := range c.Mounts {
		entry := map[string]any{"Destination": m.Dest, "RW": !m.RO, "Mode": "", "Propagation": "rprivate"}
		if m.RO {
			entry["Mode"] = "ro"
		}
		if m.Volume != "" {
			entry["Type"] = "volume"
			entry["Name"] = m.Volume
			entry["Source"] = "/var/lib/docker/volumes/" + m.Volume + "/_data"
			entry["Driver"] = "local"
			entry["Mode"] = "z"
		} else {
			entry["Type"] = "bind"
			entry["Source"] = m.Source
		}
		out = append(out, entry)
	}
	return out
}

func (s *Sim) endpoints(c *Container) map[string]any {
	out := map[string]any{}
	for _, n := range c.Networks {
		ip := ""
		if c.State == "running" {
			ip = s.ips[c.Name][n]
		}
		gw := ""
		if sub := s.subnet(n); sub != "" && ip != "" {
			gw = strings.TrimSuffix(strings.SplitN(sub, "/", 2)[0], ".0") + ".1"
		}
		prefix := 0
		if ip != "" {
			prefix = 16
		}
		out[n] = map[string]any{
			"NetworkID": s.netIDs[n], "EndpointID": hash(c.Name + n)[:64],
			"Gateway": gw, "IPAddress": ip, "IPPrefixLen": prefix,
			"MacAddress": mac(c.Name + n), "Aliases": nil,
		}
	}
	return out
}

func mac(seed string) string {
	h := hash(seed)
	return "02:42:" + h[0:2] + ":" + h[2:4] + ":" + h[4:6] + ":" + h[6:8]
}

func (s *Sim) networkMode(c *Container) string {
	if len(c.Networks) > 0 {
		return c.Networks[0]
	}
	return "bridge"
}

func (s *Sim) containerList(all bool) []any {
	out := []any{}
	for i := range s.host.Containers {
		c := &s.host.Containers[i]
		if !all && c.State == "exited" {
			continue
		}
		out = append(out, map[string]any{
			"Id": s.ids[c.Name], "Names": []string{"/" + c.Name},
			"Image": c.Image, "ImageID": imageID(c.Image),
			"Command": strings.Join(append(append([]string{}, c.Entry...), c.Cmd...), " "),
			"Created": s.createdAt(c).Unix(),
			"Ports":   s.ports(c), "Labels": s.labels(c),
			"State": c.State, "Status": s.status(c),
			"HostConfig":      map[string]any{"NetworkMode": s.networkMode(c)},
			"NetworkSettings": map[string]any{"Networks": s.endpoints(c)},
			"Mounts":          s.mounts(c),
		})
	}
	return out
}

func (s *Sim) inspect(c *Container) map[string]any {
	started := s.startedAt(c)
	state := map[string]any{
		"Status": c.State, "Running": c.State == "running", "Paused": false,
		"Restarting": c.State == "restarting", "OOMKilled": false, "Dead": false,
		"Pid": 0, "ExitCode": 0, "Error": "",
		"StartedAt":  started.UTC().Format(time.RFC3339Nano),
		"FinishedAt": "0001-01-01T00:00:00Z",
	}
	switch c.State {
	case "running":
		state["Pid"] = 1000 + int(noise(c.Name, 0)*500+500)
	case "restarting":
		state["ExitCode"] = c.ExitCode
		state["FinishedAt"] = time.Now().Add(-5 * time.Second).UTC().Format(time.RFC3339Nano)
	case "exited":
		state["ExitCode"] = c.ExitCode
		state["FinishedAt"] = started.UTC().Format(time.RFC3339Nano)
	}
	if c.Healthy {
		state["Health"] = map[string]any{"Status": "healthy", "FailingStreak": 0, "Log": []any{}}
	}
	exposed := map[string]any{}
	bindings := map[string]any{}
	for _, p := range c.Ports {
		typ := p.Type
		if typ == "" {
			typ = "tcp"
		}
		key := fmt.Sprintf("%d/%s", p.Private, typ)
		exposed[key] = map[string]any{}
		if p.Public > 0 {
			bindings[key] = []any{map[string]any{"HostIp": "", "HostPort": strconv.Itoa(p.Public)}}
		}
	}
	restart := c.Restart
	if restart == "" {
		restart = "unless-stopped"
	}
	restarts := 0
	if c.State == "restarting" {
		restarts = 37
	}
	var entry any
	if len(c.Entry) > 0 {
		entry = c.Entry
	}
	return map[string]any{
		"Id": s.ids[c.Name], "Created": s.createdAt(c).UTC().Format(time.RFC3339Nano),
		"Path": firstOf(c.Entry, c.Cmd), "Args": restOf(c.Entry, c.Cmd),
		"State": state, "Image": imageID(c.Image),
		"Name": "/" + c.Name, "RestartCount": restarts,
		"Driver": "overlay2", "Platform": "linux",
		"HostConfig": map[string]any{
			"NetworkMode":   s.networkMode(c),
			"RestartPolicy": map[string]any{"Name": restart, "MaximumRetryCount": 0},
			"PortBindings":  bindings,
			"Memory":        int64(c.MemLimMB * (1 << 20)),
			"LogConfig":     map[string]any{"Type": "json-file", "Config": map[string]any{"max-size": "10m"}},
		},
		"Mounts": s.mounts(c),
		"Config": map[string]any{
			"Hostname": s.ids[c.Name][:12], "Image": c.Image,
			"Env": c.Env, "Cmd": c.Cmd, "Entrypoint": entry,
			"Labels": s.labels(c), "Tty": false, "OpenStdin": false,
			"ExposedPorts": exposed, "WorkingDir": "",
		},
		"NetworkSettings": map[string]any{
			"Networks": s.endpoints(c), "Ports": bindings,
			"SandboxKey": "/var/run/docker/netns/" + s.ids[c.Name][:12],
		},
	}
}

func firstOf(entry, cmd []string) string {
	all := append(append([]string{}, entry...), cmd...)
	if len(all) == 0 {
		return ""
	}
	return all[0]
}

func restOf(entry, cmd []string) []string {
	all := append(append([]string{}, entry...), cmd...)
	if len(all) < 2 {
		return []string{}
	}
	return all[1:]
}

// stats is one non-streaming sample. CPU drifts slowly around the
// container's typical load, memory a few percent around its working set.
func (s *Sim) stats(c *Container) map[string]any {
	now := time.Now()
	ncpu := uint64(max(s.host.NCPU, 1))
	elapsed := uint64(now.Sub(s.start).Nanoseconds()) + 1e12
	sysPre := elapsed * ncpu
	sysDelta := uint64(1e9) * ncpu
	frac := 0.0
	mem := 0.0
	if c.State == "running" {
		t := float64(now.Unix())
		phase := float64(len(c.Name))
		frac = c.CPU * (1 + 0.35*math.Sin(t/300+phase) + 0.15*noise(c.Name, now.Unix()/10))
		frac = math.Max(frac, 0.0004)
		mem = c.MemMB * (1 + 0.03*math.Sin(t/900+phase))
	} else if c.State == "restarting" {
		frac = 0.002 * (1 + noise(c.Name, now.Unix()/10))
		mem = 18
	}
	cpuPre := uint64(float64(sysPre) * c.CPU)
	limit := c.MemLimMB
	if limit == 0 {
		limit = s.host.MemGB * 1024
	}
	usage := uint64(mem * (1 << 20))
	cpuStats := func(total, system uint64) map[string]any {
		return map[string]any{
			"cpu_usage":        map[string]any{"total_usage": total, "usage_in_kernelmode": total / 5, "usage_in_usermode": total - total/5},
			"system_cpu_usage": system, "online_cpus": ncpu,
			"throttling_data": map[string]any{"periods": 0, "throttled_periods": 0, "throttled_time": 0},
		}
	}
	return map[string]any{
		"read":         now.UTC().Format(time.RFC3339Nano),
		"preread":      now.Add(-time.Second).UTC().Format(time.RFC3339Nano),
		"name":         "/" + c.Name,
		"id":           s.ids[c.Name],
		"num_procs":    0,
		"pids_stats":   map[string]any{"current": 4 + len(c.Name)},
		"cpu_stats":    cpuStats(cpuPre+uint64(frac*float64(sysDelta)), sysPre+sysDelta),
		"precpu_stats": cpuStats(cpuPre, sysPre),
		"memory_stats": map[string]any{
			"usage": usage, "limit": uint64(limit * (1 << 20)),
			"stats": map[string]any{"inactive_file": usage / 12, "active_anon": usage / 2},
		},
		"networks": map[string]any{"eth0": map[string]any{
			"rx_bytes": uint64(elapsed/1e6) * uint64(len(c.Name)), "tx_bytes": uint64(elapsed/1e6) * 3,
			"rx_packets": elapsed / 1e9 * 40, "tx_packets": elapsed / 1e9 * 31,
		}},
	}
}

// logs writes the history (the last `tail` lines) in Docker's multiplexed
// stdout/stderr framing, then, when following, a live line every few
// seconds until the reader goes away.
func (s *Sim) logs(w http.ResponseWriter, r *http.Request, c *Container) {
	w.Header().Set("Content-Type", "application/vnd.docker.multiplexed-stream")
	w.WriteHeader(http.StatusOK)
	flush := func() {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	now := time.Now()
	lines := c.Logs
	n := len(lines)
	stamps := make([]time.Time, n)
	for i := range lines {
		// The history ends a little before now, spread over its last hour.
		stamps[i] = now.Add(-time.Duration(n-i) * 97 * time.Second)
	}
	if tail, err := strconv.Atoi(r.URL.Query().Get("tail")); err == nil && tail >= 0 && tail < n {
		lines = lines[n-tail:]
		stamps = stamps[n-tail:]
	}
	for i, line := range lines {
		writeFrame(w, c, line, stamps[i])
	}
	flush()
	if r.URL.Query().Get("follow") != "1" && r.URL.Query().Get("follow") != "true" {
		return
	}
	live := c.Live
	if len(live) == 0 {
		<-r.Context().Done()
		return
	}
	tick := time.NewTicker(4 * time.Second)
	defer tick.Stop()
	for i := 0; ; i++ {
		select {
		case <-r.Context().Done():
			return
		case t := <-tick.C:
			writeFrame(w, c, live[i%len(live)], t)
			flush()
		}
	}
}

func writeFrame(w http.ResponseWriter, c *Container, line string, at time.Time) {
	stream := byte(1)
	if strings.HasPrefix(line, "!") { // stderr
		stream = 2
		line = line[1:]
	}
	layout := c.TSLayout
	if layout == "" {
		layout = time.RFC3339
	}
	text := strings.ReplaceAll(line, "{ts}", at.Format(layout)) + "\n"
	header := make([]byte, 8)
	header[0] = stream
	binary.BigEndian.PutUint32(header[4:], uint32(len(text)))
	_, _ = w.Write(header)
	_, _ = w.Write([]byte(text))
}

// ---- images, volumes, networks ---------------------------------------------

// imageSizes are plausible compressed-on-disk sizes per repository, MB.
var imageSizes = map[string]float64{
	"jellyfin/jellyfin": 1580, "nextcloud": 1290, "vaultwarden/server": 254,
	"ghcr.io/immich-app/immich-server": 1720, "ghcr.io/immich-app/postgres": 980,
	"ghcr.io/paperless-ngx/paperless-ngx": 1430, "gitea/gitea": 178, "grafana/grafana": 482,
	"prom/prometheus": 296, "prom/node-exporter": 24, "ghcr.io/gethomepage/homepage": 214,
	"lscr.io/linuxserver/syncthing": 118, "eclipse-mosquitto": 12, "koenkk/zigbee2mqtt": 186,
	"containrrr/watchtower": 15, "postgres": 431, "redis": 117, "mariadb": 406,
}

func (s *Sim) images() []any {
	var refs []string
	seen := map[string]bool{}
	for _, c := range s.host.Containers {
		if !seen[c.Image] {
			seen[c.Image] = true
			refs = append(refs, c.Image)
		}
	}
	refs = append(refs, s.host.ExtraImages...)
	sort.Strings(refs)
	out := []any{}
	for i, ref := range refs {
		repo := ref
		if j := strings.LastIndex(ref, ":"); j > strings.LastIndex(ref, "/") {
			repo = ref[:j]
		}
		size := imageSizes[repo]
		if size == 0 {
			size = 90
		}
		tags, digests := []string{ref}, []string{repo + "@" + digest(ref)}
		if ref == "<none>" {
			tags, digests = []string{"<none>:<none>"}, []string{}
			size = 212
		}
		bytes := int64(size*(1<<20)) + int64(i)*7919
		out = append(out, map[string]any{
			"Id": imageID(ref), "ParentId": "", "RepoTags": tags, "RepoDigests": digests,
			"Created": s.start.Add(-time.Duration(45+(i*11)%90) * 24 * time.Hour).Unix(),
			"Size":    bytes, "SharedSize": -1, "VirtualSize": bytes,
			"Labels": map[string]string{}, "Containers": -1,
		})
	}
	return out
}

func (s *Sim) volumes() map[string]any {
	var names []string
	seen := map[string]bool{}
	for _, c := range s.host.Containers {
		for _, m := range c.Mounts {
			if m.Volume != "" && !seen[m.Volume] {
				seen[m.Volume] = true
				names = append(names, m.Volume)
			}
		}
	}
	names = append(names, s.host.ExtraVolumes...)
	sort.Strings(names)
	vols := []any{}
	for i, name := range names {
		labels := map[string]string{}
		if p, _, ok := strings.Cut(name, "_"); ok {
			labels["com.docker.compose.project"] = p
			labels["com.docker.compose.volume"] = strings.TrimPrefix(name, p+"_")
		}
		vols = append(vols, map[string]any{
			"Name": name, "Driver": "local", "Scope": "local",
			"Mountpoint": "/var/lib/docker/volumes/" + name + "/_data",
			"CreatedAt":  s.created.Add(time.Duration(i*13) * 24 * time.Hour).Format(time.RFC3339),
			"Labels":     labels, "Options": map[string]string{},
		})
	}
	return map[string]any{"Volumes": vols, "Warnings": []string{}}
}

func (s *Sim) networks() []any {
	out := []any{}
	for i, n := range s.allNetworks() {
		driver := "bridge"
		switch n.Name {
		case "host":
			driver = "host"
		case "none":
			driver = "null"
		}
		ipam := []any{}
		if n.Subnet != "" {
			gw := strings.TrimSuffix(strings.SplitN(n.Subnet, "/", 2)[0], ".0") + ".1"
			ipam = append(ipam, map[string]any{"Subnet": n.Subnet, "Gateway": gw})
		}
		labels := map[string]string{}
		if p, _, ok := strings.Cut(n.Name, "_"); ok && !n.External {
			labels["com.docker.compose.project"] = p
			labels["com.docker.compose.network"] = strings.TrimPrefix(n.Name, p+"_")
		}
		out = append(out, map[string]any{
			"Name": n.Name, "Id": s.netIDs[n.Name],
			"Created": s.created.Add(time.Duration(i) * 24 * time.Hour).Format(time.RFC3339Nano),
			"Scope":   "local", "Driver": driver, "EnableIPv6": false,
			"IPAM":     map[string]any{"Driver": "default", "Options": nil, "Config": ipam},
			"Internal": false, "Attachable": false, "Ingress": false,
			"Containers": map[string]any{}, "Options": map[string]string{}, "Labels": labels,
		})
	}
	return out
}
