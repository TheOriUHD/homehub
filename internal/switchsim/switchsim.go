// Package switchsim is a simulated OpenWrt switch running the switchui app,
// for the demo. It is the model the Network app draws (SL510S-4T2XS: four
// 10G copper ports, lan1–lan4, and two SFP+ cages, lan5–lan6, with the
// router on lan5), with clients, VLANs, LLDP neighbours, temperatures and a
// log, served the way the switch serves it (the API-key sign-in CGI and the
// /ubus JSON-RPC endpoint). Every name, address and MAC is invented.
//
// Six ports carry a whole home: the Proxmox nodes, an access point, an
// unmanaged office switch (desk, printer, TV, a second access point, the
// cameras behind a PoE injector switch), the router and the NAS.
//
// Traffic is a deterministic function of the port and the time, so the 5 s
// samples, the 1-minute averages and the port counters agree with each other,
// move as time passes, and come out the same after a restart. The switch
// keeps 24 hours of 1-minute averages, so HomeHub back-fills a full day of
// graphs from its first read.
//
// The sim is read-only: it answers the read methods HomeHub's driver calls
// and refuses every write as for a read-only key. Its sign-in takes any
// switchui-style key and never locks out, and every session stays valid.
package switchsim

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Key is the read-only API key the demo configures.
const Key = "swui_d3m0c0de_5f1e2d3c4b5a69788796a5b4c3d2e1f00112233445566778899"

// Model is what the switch reports, and what the Network app draws.
const Model = "SL510S-4T2XS"

const (
	fineStep    = 5
	fineSpan    = 3600
	coarseStep  = 60
	coarseSpan  = 24 * 3600
	mbit        = 1e6
	vlanDefault = 1
	vlanServers = 10
	vlanIoT     = 20
	vlanGuest   = 30
	vlanCameras = 40
	uplinkPort  = "lan5"
)

type member struct {
	ID     int  `json:"id"`
	Tagged bool `json:"tagged"`
	Pvid   bool `json:"pvid"`
}

// port is one front-panel port. rx and tx are the mean rates in bit/s, seen
// from the switch (rx is what the device sends).
type port struct {
	name, media, desc string
	speed             int // Mbit/s; 0 is no link
	rx, tx            float64
	vlans             []member
	// shape picks the traffic pattern: "home" follows the day, "backup"
	// adds the nightly backup burst, "uplink" is the sum of the others.
	shape string
	// wan is the share of the port's traffic that goes to the internet.
	wan float64
}

type client struct {
	mac, ip, host, alias string
	vlan, port           int
	firstAgo, lastAgo    time.Duration
	gone                 bool
	services             []string
}

// Sim is one simulated switch.
type Sim struct {
	start time.Time
	boot  time.Time
	ports []port
	devs  []client
	// vendors maps an OUI (first three octets) to its maker.
	vendors map[string]string

	mu      sync.Mutex
	signins []int64
	sids    int
}

func untagged(id int) []member { return []member{{ID: id, Pvid: true}} }

func trunk(pvid int, tagged ...int) []member {
	out := []member{{ID: pvid, Pvid: true}}
	for _, id := range tagged {
		out = append(out, member{ID: id, Tagged: true})
	}
	return out
}

// New builds the switch as it stands now.
func New() *Sim {
	now := time.Now()
	s := &Sim{start: now, boot: now.Add(-(12*24*time.Hour + 7*time.Hour + 41*time.Minute))}
	s.ports = []port{
		{name: "lan1", media: "rj45", desc: "pve1", speed: 10000, rx: 44 * mbit, tx: 70 * mbit, wan: 0.3,
			vlans: trunk(vlanServers, vlanDefault, vlanIoT, vlanCameras), shape: "backup"},
		{name: "lan2", media: "rj45", desc: "pve2", speed: 10000, rx: 58 * mbit, tx: 46 * mbit, wan: 0.3,
			vlans: trunk(vlanServers, vlanDefault, vlanIoT), shape: "backup"},
		{name: "lan3", media: "rj45", desc: "AP living room", speed: 2500, rx: 14 * mbit, tx: 96 * mbit, wan: 0.6,
			vlans: trunk(vlanDefault, vlanIoT, vlanGuest), shape: "home"},
		{name: "lan4", media: "rj45", desc: "Office switch", speed: 1000, rx: 31 * mbit, tx: 118 * mbit, wan: 0.35,
			vlans: trunk(vlanDefault, vlanIoT, vlanGuest, vlanCameras), shape: "home"},
		{name: "lan5", media: "sfp", desc: "Router", speed: 10000,
			vlans: trunk(vlanDefault, vlanServers, vlanIoT, vlanGuest, vlanCameras), shape: "uplink"},
		{name: "lan6", media: "sfp", desc: "NAS", speed: 10000, rx: 52 * mbit, tx: 124 * mbit, wan: 0.05,
			vlans: untagged(vlanServers), shape: "home"},
	}
	h := time.Hour
	d := 24 * h
	s.devs = []client{
		// The router, one MAC per VLAN interface as most routers do.
		{mac: "a0:36:9f:4c:21:e0", ip: "10.0.1.1", host: "gateway", port: 5, vlan: vlanDefault, firstAgo: 12 * d},
		{mac: "a0:36:9f:4c:21:e0", ip: "10.0.10.1", port: 5, vlan: vlanServers, firstAgo: 12 * d},
		{mac: "a0:36:9f:4c:21:e0", ip: "10.0.20.1", port: 5, vlan: vlanIoT, firstAgo: 12 * d},
		{mac: "a0:36:9f:4c:21:e0", ip: "10.0.30.1", port: 5, vlan: vlanGuest, firstAgo: 12 * d},
		{mac: "a0:36:9f:4c:21:e0", ip: "10.0.40.1", port: 5, vlan: vlanCameras, firstAgo: 12 * d},
		// Proxmox nodes and their guests (the Proxmox demo's names).
		{mac: "3c:ec:ef:a1:07:3a", ip: "10.0.10.11", host: "pve1", port: 1, vlan: vlanServers, firstAgo: 12 * d},
		{mac: "bc:24:11:5e:91:0c", ip: "10.0.10.101", host: "web-01", port: 1, vlan: vlanServers, firstAgo: 9 * d},
		{mac: "bc:24:11:2a:44:d7", ip: "10.0.10.102", host: "db-01", port: 1, vlan: vlanServers, firstAgo: 12 * d},
		{mac: "bc:24:11:81:3f:60", ip: "10.0.10.200", host: "proxy", port: 1, vlan: vlanServers, firstAgo: 12 * d},
		{mac: "bc:24:11:c7:0e:19", ip: "10.0.40.10", host: "nvr", port: 1, vlan: vlanCameras, firstAgo: 12 * d},
		{mac: "dc:a6:32:7f:10:5b", ip: "10.0.10.40", host: "homeassistant", alias: "Home Assistant", port: 1, vlan: vlanServers, firstAgo: 12 * d, services: []string{"home-assistant", "matter"}},
		{mac: "dc:a6:32:7f:10:5b", ip: "10.0.20.40", port: 1, vlan: vlanIoT, firstAgo: 12 * d},
		{mac: "3c:ec:ef:a1:09:f2", ip: "10.0.10.12", host: "pve2", port: 2, vlan: vlanServers, firstAgo: 12 * d},
		{mac: "bc:24:11:0d:6b:a8", ip: "10.0.10.103", host: "k8s-master", port: 2, vlan: vlanServers, firstAgo: 12 * d},
		{mac: "bc:24:11:9b:52:e4", ip: "10.0.10.104", host: "k8s-worker-1", port: 2, vlan: vlanServers, firstAgo: 12 * d},
		{mac: "bc:24:11:47:c8:31", ip: "10.0.10.201", host: "pihole", port: 2, vlan: vlanServers, firstAgo: 12 * d, services: []string{"dns"}},
		{mac: "bc:24:11:3d:91:4e", ip: "10.0.10.30", host: "pbs-01", alias: "Backup server", port: 2, vlan: vlanServers, firstAgo: 12 * d},
		{mac: "bc:24:11:e2:19:7b", ip: "10.0.10.105", host: "win11-play", port: 2, vlan: vlanServers, firstAgo: 6 * d, lastAgo: 3*d + 5*h, gone: true},
		// The living-room access point and its Wi-Fi clients.
		{mac: "78:8a:20:c4:5f:91", ip: "10.0.1.32", host: "ap-living-room", port: 3, vlan: vlanDefault, firstAgo: 12 * d},
		{mac: "f0:18:98:7a:22:e0", ip: "10.0.1.82", host: "ipad", alias: "iPad", port: 3, vlan: vlanDefault, firstAgo: 12 * d},
		{mac: "3c:fd:fe:9a:61:b8", ip: "10.0.1.83", host: "laptop-work", port: 3, vlan: vlanDefault, firstAgo: 4 * d},
		{mac: "64:95:6c:1e:d4:07", ip: "10.0.1.70", host: "living-room-tv", alias: "Living room TV", port: 3, vlan: vlanDefault, firstAgo: 12 * d, services: []string{"airplay"}},
		{mac: "24:0a:c4:30:5d:11", ip: "10.0.20.90", host: "robot-vacuum", port: 3, vlan: vlanIoT, firstAgo: 12 * d},
		{mac: "a4:cf:12:51:a0:3e", ip: "10.0.20.83", host: "shelly-living", port: 3, vlan: vlanIoT, firstAgo: 12 * d},
		{mac: "5c:aa:fd:2b:71:09", ip: "10.0.20.62", host: "speaker-living", port: 3, vlan: vlanIoT, firstAgo: 12 * d, services: []string{"airplay"}},
		{mac: "5c:aa:fd:2b:6e:c4", ip: "10.0.20.61", host: "speaker-kitchen", alias: "Kitchen speaker", port: 3, vlan: vlanIoT, firstAgo: 12 * d, services: []string{"airplay", "spotify-connect"}},
		{mac: "a4:cf:12:0b:7d:e8", ip: "10.0.20.70", host: "solar-inverter", port: 3, vlan: vlanIoT, firstAgo: 12 * d, services: []string{"modbus"}},
		{mac: "6a:2e:91:d4:07:bb", ip: "10.0.30.112", host: "guest-phone", port: 3, vlan: vlanGuest, firstAgo: 26 * h},
		{mac: "9e:13:5a:c0:4e:28", ip: "10.0.30.117", port: 3, vlan: vlanGuest, firstAgo: 30 * h, lastAgo: 9 * h, gone: true},
		// The unmanaged office switch: desk, printer, the upstairs access
		// point and the cameras on their PoE switch, all behind port 4.
		{mac: "04:d9:f5:6c:2e:93", ip: "10.0.1.50", host: "workstation", alias: "Desk PC", port: 4, vlan: vlanDefault, firstAgo: 12 * d},
		{mac: "f0:18:98:42:a7:3c", ip: "10.0.1.80", host: "macbook", alias: "MacBook", port: 4, vlan: vlanDefault, firstAgo: 10 * d},
		{mac: "00:80:77:b4:5a:12", ip: "10.0.1.60", host: "printer-office", alias: "Office printer", port: 4, vlan: vlanDefault, firstAgo: 12 * d, services: []string{"ipp"}},
		{mac: "28:3f:69:8a:b2:51", ip: "10.0.1.71", host: "game-console", port: 4, vlan: vlanDefault, firstAgo: 11 * d},
		{mac: "24:5a:4c:8b:02:6e", ip: "10.0.1.31", host: "ap-upstairs", port: 4, vlan: vlanDefault, firstAgo: 12 * d},
		{mac: "f0:18:98:7a:13:5d", ip: "10.0.1.81", host: "iphone", alias: "Phone", port: 4, vlan: vlanDefault, firstAgo: 12 * d},
		{mac: "a4:cf:12:51:9c:02", ip: "10.0.20.81", host: "shelly-bedroom", port: 4, vlan: vlanIoT, firstAgo: 12 * d},
		{mac: "a4:cf:12:51:9c:47", ip: "10.0.20.82", host: "shelly-office", port: 4, vlan: vlanIoT, firstAgo: 12 * d},
		{mac: "24:0a:c4:9e:3b:70", ip: "10.0.20.51", host: "zigbee-coordinator", port: 4, vlan: vlanIoT, firstAgo: 12 * d},
		{mac: "00:40:8c:e1:52:0a", ip: "10.0.40.21", host: "cam-front-door", port: 4, vlan: vlanCameras, firstAgo: 12 * d, services: []string{"rtsp", "onvif"}},
		{mac: "00:40:8c:e1:52:1b", ip: "10.0.40.22", host: "cam-driveway", port: 4, vlan: vlanCameras, firstAgo: 12 * d, services: []string{"rtsp", "onvif"}},
		{mac: "00:40:8c:e1:53:7c", ip: "10.0.40.23", host: "cam-garden", port: 4, vlan: vlanCameras, firstAgo: 12 * d, services: []string{"rtsp", "onvif"}},
		{mac: "00:40:8c:e1:53:8d", ip: "10.0.40.24", host: "cam-garage", port: 4, vlan: vlanCameras, firstAgo: 12 * d, services: []string{"rtsp", "onvif"}},
		{mac: "00:40:8c:f0:11:a4", ip: "10.0.40.25", host: "doorbell", port: 4, vlan: vlanCameras, firstAgo: 12 * d, services: []string{"rtsp", "sip"}},
		// The NAS on its 10G DAC.
		{mac: "ac:1f:6b:3d:88:10", ip: "10.0.10.20", host: "truenas", port: 6, vlan: vlanServers, firstAgo: 12 * d, services: []string{"smb", "nfs"}},
	}
	s.vendors = map[string]string{
		"a0:36:9f": "Intel Corporate",
		"3c:fd:fe": "Intel Corporate",
		"3c:ec:ef": "Super Micro Computer, Inc.",
		"ac:1f:6b": "Super Micro Computer, Inc.",
		"bc:24:11": "Proxmox Server Solutions GmbH",
		"dc:a6:32": "Raspberry Pi Trading Ltd",
		"04:d9:f5": "ASUSTek COMPUTER INC.",
		"00:80:77": "Brother industries, LTD.",
		"00:40:8c": "Axis Communications AB",
		"24:0a:c4": "Espressif Inc.",
		"a4:cf:12": "Espressif Inc.",
		"5c:aa:fd": "Sonos, Inc.",
		"f0:18:98": "Apple, Inc.",
		"24:5a:4c": "Ubiquiti Inc",
		"78:8a:20": "Ubiquiti Inc",
	}
	return s
}

// ---- traffic ---------------------------------------------------------------

func jitter(seed string, t int64) float64 {
	h := fnv.New32a()
	_, _ = fmt.Fprintf(h, "%s|%d", seed, t)
	return float64(h.Sum32()%1000)/1000 - 0.5
}

// daily is the household's day: quiet at night, a lunch bump, busy evenings.
func daily(t int64) float64 {
	lt := time.Unix(t, 0)
	hour := float64(lt.Hour()) + float64(lt.Minute())/60 + float64(lt.Second())/3600
	bump := func(at, width float64) float64 {
		d := math.Abs(hour - at)
		d = math.Min(d, 24-d)
		return math.Exp(-d * d / (2 * width * width))
	}
	return 0.32 + 0.8*bump(20.5, 2.6) + 0.35*bump(12.8, 1.8) + 0.2*bump(8, 1.2)
}

// backupBurst is the nightly backup run, 02:30 to about 03:20.
func backupBurst(t int64) float64 {
	lt := time.Unix(t, 0)
	m := lt.Hour()*60 + lt.Minute()
	if m < 150 || m > 200 {
		return 0
	}
	return math.Sin(float64(m-150) / 50 * math.Pi)
}

func wave(i int, t int64) float64 {
	f := float64(t)
	k := float64(i)
	return 0.16*math.Sin(2*math.Pi*f/420+k*1.7) + 0.11*math.Sin(2*math.Pi*f/1380+k*0.9) + 0.07*math.Sin(2*math.Pi*f/97+k*2.3)
}

// rate is port i's rx and tx in bit/s at t; fine adds the 5 s jitter that the
// 1-minute averages smooth away.
func (s *Sim) rate(i int, t int64, fine bool) (float64, float64) {
	p := s.ports[i]
	if p.speed == 0 {
		return 0, 0
	}
	if p.shape == "uplink" {
		var rx, tx float64
		for j := range s.ports {
			if j == i {
				continue
			}
			r, x := s.rate(j, t, fine)
			rx += x * s.ports[j].wan // what clients download came in from the router
			tx += r * s.ports[j].wan
		}
		return rx, tx
	}
	// The office port carries four camera streams around the clock.
	const cameras = 19 * mbit
	floor := 0.0
	if p.name == "lan4" {
		floor = cameras
	}
	noise := 1 + wave(i, t)
	if fine {
		noise += 0.12 * jitter(p.name, t)
	}
	mult := daily(t)
	rx, tx := floor+p.rx*mult*noise, p.tx*mult*noise
	if p.shape == "backup" {
		// pve1 and pve2 send their guests to the backup server on pve2.
		b := backupBurst(t)
		if p.name == "lan1" {
			tx += 520 * mbit * b
		} else {
			rx += 520 * mbit * b
		}
	}
	if p.name == "lan1" {
		tx += cameras * 0.98 // the NVR receives the camera streams
	}
	return math.Max(rx, 0), math.Max(tx, 0)
}

func (s *Sim) health(t int64, fine bool) (cpu, mem, temp float64) {
	d := daily(t)
	j := 0.0
	if fine {
		j = jitter("cpu", t)
	}
	cpu = 9 + 7*d + 3*wave(3, t) + 2*j
	mem = 43.5 + 1.2*math.Sin(float64(t)/5400)
	temp = 54 + 4*d + 1.5*wave(5, t)
	return math.Round(cpu*10) / 10, math.Round(mem*10) / 10, math.Round(temp*10) / 10
}

func (s *Sim) history(rng string, since, now int64) map[string]any {
	step, span := int64(fineStep), int64(fineSpan)
	fine := rng != "coarse"
	if !fine {
		step, span = coarseStep, coarseSpan
	}
	names := make([]string, len(s.ports))
	for i, p := range s.ports {
		names[i] = p.name
	}
	samples := []map[string]any{}
	end := now / step * step
	if !fine {
		end -= step // the running minute is not averaged yet
	}
	for t := (now - span) / step * step; t <= end; t += step {
		if t <= since {
			continue
		}
		rx := make([]any, len(s.ports))
		tx := make([]any, len(s.ports))
		for i := range s.ports {
			r, x := s.rate(i, t, fine)
			rx[i], tx[i] = math.Round(r), math.Round(x)
		}
		cpu, mem, temp := s.health(t, fine)
		samples = append(samples, map[string]any{"t": t, "rx": rx, "tx": tx, "cpu": cpu, "mem": mem, "temp": temp})
	}
	return map[string]any{"ports": names, "step": step, "samples": samples}
}

// ---- answers ---------------------------------------------------------------

func (s *Sim) status(now time.Time) map[string]any {
	t := now.Unix()
	cpu, mem, temp := s.health(t, true)
	phy := func(base float64) float64 { return math.Round((base+temp-56)*10) / 10 }
	return map[string]any{
		"hostname": "core-switch", "description": "Core Switch", "model": Model, "board": "sl510s-4t2xs",
		"release": map[string]any{"distribution": "OpenWrt", "version": "SNAPSHOT", "revision": "r31204-6c2f8e19ab",
			"description": "OpenWrt SNAPSHOT r31204-6c2f8e19ab"},
		"kernel": "6.12.58", "mac": "d0:0d:4e:52:a0:01", "uptime": int64(now.Sub(s.boot).Seconds()),
		"cpu": cpu, "memory": mem,
		"temperatures": []any{
			map[string]any{"name": "cpu-thermal", "celsius": temp, "max": nil},
			map[string]any{"name": "Port 5 module", "celsius": 39.8, "max": 90},
			map[string]any{"name": "Port 1 PHY", "celsius": phy(68), "max": nil},
			map[string]any{"name": "Port 2 PHY", "celsius": phy(66.5), "max": nil},
			map[string]any{"name": "Port 3 PHY", "celsius": phy(63), "max": nil},
			map[string]any{"name": "Port 4 PHY", "celsius": phy(61.5), "max": nil},
			map[string]any{"name": "Fan controller", "celsius": 37.5, "max": nil, "fan_chip": true},
			map[string]any{"name": "Port 5 module PHY", "celsius": 47.2, "max": 60},
		},
		"fans": []any{map[string]any{"name": "Fan", "rpm": 3140 + int(40*jitter("fan", t/30))}},
		"management": map[string]any{"interface": "lan", "device": "switch.1", "vlan": vlanDefault, "mode": "static",
			"ip": "10.0.1.2", "prefix": 24, "gateway": "10.0.1.1", "dns": []any{"10.0.10.201", "10.0.1.1"}},
		"time": t,
	}
}

// average is a port's mean rate over a long stretch, for the counters.
func (s *Sim) average(i int) (float64, float64) {
	p := s.ports[i]
	if p.shape == "uplink" {
		var rx, tx float64
		for j := range s.ports {
			if j == i {
				continue
			}
			r, x := s.average(j)
			rx += x * s.ports[j].wan
			tx += r * s.ports[j].wan
		}
		return rx, tx
	}
	if p.speed == 0 {
		return 0, 0
	}
	return p.rx * 0.62, p.tx * 0.62
}

func (s *Sim) portsAnswer(now time.Time) map[string]any {
	up := now.Sub(s.boot).Seconds()
	out := []any{}
	for i, p := range s.ports {
		ar, at := s.average(i)
		rxB, txB := int64(ar/8*up)+int64(i)*7_340_032, int64(at/8*up)+int64(i)*3_145_728
		stats := map[string]any{
			"rx_bytes": rxB, "tx_bytes": txB, "rx_packets": rxB / 912, "tx_packets": txB / 1068,
			"rx_errors": 0, "tx_errors": 0, "rx_crc_errors": 0, "rx_dropped": 0, "tx_dropped": 0, "local_dropped": 0,
			"filtered": 0, "multicast": int64(up / 11),
		}
		if p.name == "lan4" {
			// The long cable to the office: a few damaged frames an hour.
			n := int64(up/600) + 3
			stats["rx_errors"], stats["rx_crc_errors"] = n, n
		}
		row := map[string]any{
			"name": p.name, "media": p.media, "enabled": true, "up": p.speed > 0,
			"speed": nil, "duplex": nil, "mtu": 1500, "description": p.desc, "stats": stats,
		}
		if p.speed > 0 {
			row["speed"], row["duplex"] = p.speed, "full"
		}
		out = append(out, row)
	}
	return map[string]any{"ports": out}
}

// linkSince is when a port last came up.
func (s *Sim) linkSince(name string) int64 {
	switch name {
	case "lan3":
		return s.start.Add(-5*time.Hour + 60*time.Second).Unix()
	case "lan4":
		return s.start.Add(-3*time.Hour - 12*time.Minute).Unix()
	}
	return s.boot.Add(48 * time.Second).Unix()
}

func (s *Sim) devicesAnswer(now time.Time) map[string]any {
	t := now.Unix()
	devices := []any{}
	names := []any{}
	seenName := map[string]bool{}
	for k, d := range s.devs {
		last := t - int64(d.lastAgo.Seconds()) - int64(k%7)
		if d.gone {
			last = s.start.Add(-d.lastAgo).Unix()
		}
		row := map[string]any{"mac": d.mac, "vlan": d.vlan, "port": fmt.Sprintf("lan%d", d.port),
			"first": s.start.Add(-d.firstAgo).Unix(), "last": last}
		if d.gone {
			row["gone"] = true
		}
		devices = append(devices, row)
		// The switch keeps one announcement per MAC: a router's first
		// interface stands for all of them.
		if d.ip == "" || seenName[d.mac] {
			continue
		}
		seenName[d.mac] = true
		n := map[string]any{"mac": d.mac, "seen": last, "ip": d.ip, "ipFrom": "arp", "arpAt": last}
		if d.host != "" {
			n["hostname"] = d.host
			n["ipFrom"] = "dhcp"
			n["dhcpAt"] = last - 1800
		}
		if len(d.services) > 0 {
			n["services"] = d.services
			n["mdnsHost"] = d.host
			n["mdnsAt"] = last - 40
		}
		names = append(names, n)
	}
	links := map[string]any{}
	for _, p := range s.ports {
		if p.speed > 0 {
			links[p.name] = map[string]any{"up": true, "speed": p.speed, "since": s.linkSince(p.name)}
		} else {
			links[p.name] = map[string]any{"up": false, "speed": nil, "since": nil}
		}
	}
	up := now.Sub(s.boot).Seconds()
	return map[string]any{
		"devices": devices, "links": links, "boot": s.boot.Unix(), "names": names,
		"listening": []any{"dhcp-requests", "dhcp-replies", "mdns", "arp"},
		"heard":     map[string]any{"devices": len(s.devs), "dhcp": int64(up / 410), "arp": int64(up * 1.9), "mdns": int64(up * 3.4)},
	}
}

// lldp: the unmanaged office switch drops LLDP, so port 4 has no neighbour.
func (s *Sim) lldp() map[string]any {
	return map[string]any{"available": true, "neighbors": []any{
		map[string]any{"localPort": "lan5", "chassisId": "a0:36:9f:4c:21:e0", "name": "gateway", "description": "FreeBSD 14.3-RELEASE amd64, router",
			"portId": "ix0", "portDescription": "LAN trunk", "ttl": 120, "capabilities": []any{"router", "bridge"}},
		map[string]any{"localPort": "lan1", "chassisId": "3c:ec:ef:a1:07:3a", "name": "pve1", "description": "Debian GNU/Linux 12 (bookworm) Linux 6.8.12-9-pve",
			"portId": "enp2s0f0", "portDescription": "enp2s0f0", "ttl": 120},
		map[string]any{"localPort": "lan2", "chassisId": "3c:ec:ef:a1:09:f2", "name": "pve2", "description": "Debian GNU/Linux 12 (bookworm) Linux 6.8.12-9-pve",
			"portId": "enp2s0f0", "portDescription": "enp2s0f0", "ttl": 120},
		map[string]any{"localPort": "lan3", "chassisId": "78:8a:20:c4:5f:91", "name": "ap-living-room", "description": "Wi-Fi 6E access point, firmware 6.7.31",
			"portId": "eth0", "portDescription": "eth0", "ttl": 120, "capabilities": []any{"wlan", "bridge"}},
		map[string]any{"localPort": "lan6", "chassisId": "ac:1f:6b:3d:88:10", "name": "truenas", "description": "TrueNAS SCALE 25.04, Linux 6.12",
			"portId": "enp65s0f1", "portDescription": "enp65s0f1", "ttl": 120},
	}}
}

func (s *Sim) vlans() map[string]any {
	ports := map[string]any{}
	for _, p := range s.ports {
		ports[p.name] = p.vlans
	}
	return map[string]any{"bridge": "switch", "vlans": []any{
		map[string]any{"id": vlanDefault, "name": "Default", "section": "vlan1", "local": true},
		map[string]any{"id": vlanServers, "name": "Servers", "section": "vlan10", "local": false},
		map[string]any{"id": vlanIoT, "name": "IoT", "section": "vlan20", "local": false},
		map[string]any{"id": vlanGuest, "name": "Guest", "section": "vlan30", "local": false},
		map[string]any{"id": vlanCameras, "name": "Cameras", "section": "vlan40", "local": false},
	}, "ports": ports}
}

func (s *Sim) stp() map[string]any {
	const id = "7000.d00d4e52a001"
	ports := []any{}
	for _, p := range s.ports {
		state := "forwarding"
		if p.speed == 0 {
			state = "disabled"
		}
		cost := 2
		switch {
		case p.speed >= 10000:
			cost = 2
		case p.speed >= 2500:
			cost = 3
		case p.speed > 0:
			cost = 4
		}
		ports = append(ports, map[string]any{"port": p.name, "state": state, "cost": cost, "designatedRoot": id, "designatedBridge": id})
	}
	return map[string]any{"bridge": "switch", "enabled": true, "bridgeId": id, "rootId": id, "rootPort": 0, "rootCost": 0,
		"topologyChanges": 7, "priority": 28672, "forwardDelay": 8, "helloTime": 1, "maxAge": 10, "ageingTime": 300,
		"snooping": true, "querier": false, "queryInterval": 125, "mtu": 1500, "ports": ports}
}

func (s *Sim) fan(now time.Time) map[string]any {
	t := now.Unix()
	return map[string]any{"present": true,
		"config": map[string]any{"mode": "auto", "profile": "balanced", "fixed": 40, "pwm": 1, "freq": 22500},
		"state": map[string]any{"at": t, "chip": "adt7476", "mode": "auto", "profile": "balanced", "pwm": 1, "duty": 42, "wanted": 42,
			"by": "Port 1 PHY", "celsius": 68, "limit": nil, "reason": nil, "ok": true, "frequency": 22500,
			"fans": []any{map[string]any{"n": 1, "rpm": 3140}}},
		"profiles": map[string]any{"quiet": map[string]any{"window": 20, "min": 25}, "balanced": map[string]any{"window": 25, "min": 30},
			"cool": map[string]any{"window": 30, "min": 40}}}
}

func (s *Sim) optics() map[string]any {
	return map[string]any{"modules": []any{
		map[string]any{"port": "lan5", "present": true, "identifier": "SFP/SFP+/SFP28", "vendor": "GENERIC", "part": "SFP-10G-SR",
			"serial": "G2410SR0417", "connector": "LC", "wavelength": "850 nm", "temperature": "39.8 C", "voltage": "3.29 V",
			"bias": "6.12 mA", "txPower": "-2.41 dBm", "rxPower": "-3.07 dBm"},
		map[string]any{"port": "lan6", "present": true, "identifier": "SFP/SFP+/SFP28", "vendor": "GENERIC", "part": "DAC-10G-2M",
			"serial": "D2407C1182", "connector": "Copper pigtail", "wavelength": "", "temperature": "", "voltage": "",
			"bias": "", "txPower": "", "rxPower": ""},
	}}
}

func (s *Sim) healthAnswer(now time.Time) map[string]any {
	return map[string]any{"health": map[string]any{"at": now.Add(-3 * time.Minute).Unix(), "items": []any{
		map[string]any{"id": "keep", "title": "Kept by updates", "state": "ok", "detail": "This app and its data stay when the firmware is updated."},
		map[string]any{"id": "backup", "title": "Backups to Git", "state": "ok", "detail": "The last backup ran at 03:00."},
		map[string]any{"id": "time", "title": "Clock", "state": "ok", "detail": "Synchronised with 10.0.1.1."},
		map[string]any{"id": "storage", "title": "Storage", "state": "ok", "detail": "38 % of the overlay is in use."},
	}}, "repairs": []any{map[string]any{"at": s.start.Add(-40 * 24 * time.Hour).Unix(), "what": "Marked the switch as set up"}}, "running": nil}
}

func (s *Sim) historyList() map[string]any {
	at := func(d time.Duration) int64 { return s.start.Add(-d).Unix() }
	day := 24 * time.Hour
	return map[string]any{"keep": 50, "versions": []any{
		map[string]any{"id": 1, "t": at(40 * day), "source": "start", "what": nil, "changes": []any{}},
		map[string]any{"id": 2, "t": at(39 * day), "source": "app", "what": "VLANs for servers, IoT, guests and cameras", "changes": []any{
			map[string]any{"file": "network", "section": "vlan40", "type": "bridge-vlan", "kind": "added", "option": "vlan", "from": nil, "to": "40", "vlan": 40}}},
		map[string]any{"id": 3, "t": at(21 * day), "source": "app", "what": "Port 4: Office switch", "changes": []any{
			map[string]any{"file": "switchui", "section": "lan4", "type": "port", "kind": "changed", "option": "description", "from": nil, "to": "Office switch", "vlan": nil}}},
		map[string]any{"id": 4, "t": at(6 * day), "source": "app", "what": "Port 6: NAS on VLAN 10", "changes": []any{
			map[string]any{"file": "network", "section": "lan6", "type": "bridge-vlan", "kind": "changed", "option": "pvid", "from": "1", "to": "10", "vlan": 10}}},
	}}
}

func (s *Sim) state() map[string]any {
	aliases := map[string]any{}
	for _, d := range s.devs {
		if d.alias != "" {
			aliases[d.mac] = d.alias
		}
	}
	return map[string]any{"profiles": []any{}, "assignments": map[string]any{}, "aliases": aliases, "unifi": map[string]any{"configured": false}}
}

// log is the switch's own log: links, sign-ins and the office cable's errors.
func (s *Sim) log(now time.Time) []map[string]any {
	at := func(d time.Duration) int64 { return s.start.Add(-d).Unix() }
	out := []map[string]any{
		{"t": s.boot.Unix(), "type": "boot"},
		{"t": at(3*time.Hour + 14*time.Minute), "type": "link-down", "port": "lan4", "speed": nil},
		{"t": at(3*time.Hour + 12*time.Minute), "type": "link-up", "port": "lan4", "speed": 1000},
		{"t": at(5*time.Hour + 2*time.Minute), "type": "link-down", "port": "lan3", "speed": nil},
		{"t": at(5*time.Hour - 60*time.Second), "type": "link-up", "port": "lan3", "speed": 2500},
		{"t": at(2 * time.Hour), "type": "signin", "user": "admin", "from": "10.0.1.50", "method": "password", "role": "admin"},
	}
	// The office cable: a handful of damaged frames, logged hourly.
	for h := s.start.Add(-6 * time.Hour).Truncate(time.Hour); !h.After(now); h = h.Add(time.Hour) {
		t := h.Add(17 * time.Minute)
		if t.After(now) {
			break
		}
		out = append(out, map[string]any{"t": t.Unix(), "type": "errors", "port": "lan4",
			"damaged": 4 + int(6*(jitter("crc", t.Unix())+0.5)), "dropped": 0, "minutes": 60})
	}
	s.mu.Lock()
	for _, t := range s.signins {
		out = append(out, map[string]any{"t": t, "type": "signin", "user": "HomeHub", "from": "10.0.10.50", "method": "apikey", "role": "readonly"})
	}
	s.mu.Unlock()
	return out
}

func (s *Sim) events() []map[string]any {
	at := func(d time.Duration) int64 { return s.start.Add(-d).Unix() }
	return []map[string]any{
		{"t": s.boot.Add(30 * time.Second).Unix(), "type": "start"},
		{"t": at(30 * time.Hour), "type": "device-seen", "mac": "9e:13:5a:c0:4e:28", "vlan": vlanGuest, "port": "lan3"},
		{"t": at(26 * time.Hour), "type": "device-seen", "mac": "6a:2e:91:d4:07:bb", "vlan": vlanGuest, "port": "lan3"},
		{"t": at(9 * time.Hour), "type": "device-gone", "mac": "9e:13:5a:c0:4e:28", "vlan": vlanGuest, "port": "lan3"},
		{"t": at(4*24*time.Hour + 2*time.Hour), "type": "device-seen", "mac": "3c:fd:fe:9a:61:b8", "vlan": vlanDefault, "port": "lan3"},
		{"t": at(3*time.Hour + 40*time.Minute), "type": "device-moved", "mac": "f0:18:98:7a:13:5d", "vlan": vlanDefault, "port": "lan4", "from": "lan3"},
		{"t": at(3*24*time.Hour + 5*time.Hour), "type": "device-gone", "mac": "bc:24:11:e2:19:7b", "vlan": vlanServers, "port": "lan2"},
		{"t": at(50 * time.Minute), "type": "device-moved", "mac": "f0:18:98:7a:22:e0", "vlan": vlanDefault, "port": "lan3", "from": "lan4"},
	}
}

func after(list []map[string]any, since int64) []map[string]any {
	out := []map[string]any{}
	for _, e := range list {
		if t, _ := e["t"].(int64); since == 0 || t > since {
			out = append(out, e)
		}
	}
	return out
}

func (s *Sim) vendorLookup(args map[string]any) map[string]any {
	macs, _ := args["macs"].([]any)
	out := map[string]string{}
	for _, m := range macs {
		mac := strings.ToLower(fmt.Sprint(m))
		if len(mac) >= 8 {
			if v, ok := s.vendors[mac[:8]]; ok {
				out[mac] = v
			}
		}
	}
	return map[string]any{"vendors": out}
}

// ---- transport -------------------------------------------------------------

// Handler serves the sign-in CGI and /ubus.
func (s *Sim) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/cgi-bin/switchui-auth/key" && r.Method == http.MethodPost:
			s.signIn(w, r)
		case r.URL.Path == "/ubus" && r.Method == http.MethodPost:
			s.ubus(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func reply(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// signIn takes any switchui key: the demo has nothing to protect, and a
// refusal would only stop HomeHub for good (a 401 means "revoked").
func (s *Sim) signIn(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer swui_") {
		reply(w, http.StatusUnauthorized, map[string]any{"error": "Unknown or revoked API key."})
		return
	}
	s.mu.Lock()
	s.sids++
	sid := fmt.Sprintf("%032x", s.sids)
	s.signins = append(s.signins, time.Now().Unix())
	s.mu.Unlock()
	reply(w, http.StatusOK, map[string]any{"ubus_rpc_session": sid, "timeout": 3600, "role": "readonly",
		"user": "API key “HomeHub”", "name": "HomeHub"})
}

func (s *Sim) ubus(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var req struct {
		Method string            `json:"method"`
		Params []json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(raw, &req); err != nil || req.Method != "call" || len(req.Params) != 4 {
		reply(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": 1, "error": map[string]any{"code": -32600, "message": "Invalid request"}})
		return
	}
	var object, method string
	var args map[string]any
	_ = json.Unmarshal(req.Params[1], &object)
	_ = json.Unmarshal(req.Params[2], &method)
	_ = json.Unmarshal(req.Params[3], &args)
	body := s.Answer(object+"."+method, args, time.Now())
	if body == nil {
		// A write, or a method the sim does not have: refused as for a
		// read-only key.
		reply(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": 1, "error": map[string]any{"code": -32002, "message": "Access denied"}})
		return
	}
	reply(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": 1, "result": []any{0, body}})
}

// Answer is one read method's result at now, or nil for anything else.
func (s *Sim) Answer(name string, args map[string]any, now time.Time) any {
	since := func() int64 { v, _ := args["since"].(float64); return int64(v) }
	switch name {
	case "switchui.status":
		return s.status(now)
	case "switchui.ports":
		return s.portsAnswer(now)
	case "switchui-stats.devices":
		return s.devicesAnswer(now)
	case "switchui-stats.history":
		rng, _ := args["range"].(string)
		return s.history(rng, since(), now.Unix())
	case "switchui-stats.log":
		return map[string]any{"log": after(s.log(now), since()), "boot": s.boot.Unix()}
	case "switchui-stats.events":
		return map[string]any{"events": after(s.events(), since())}
	case "switchui.lldp":
		return s.lldp()
	case "switchui.vlans":
		return s.vlans()
	case "switchui.ctl.stp_status":
		return s.stp()
	case "switchui.ctl.fan_status":
		return s.fan(now)
	case "switchui.optics":
		return s.optics()
	case "switchui.ctl.health":
		return s.healthAnswer(now)
	case "switchui.ctl.history_list":
		return s.historyList()
	case "switchui.ctl.state":
		return s.state()
	case "switchui.ctl.runtime_state":
		return map[string]any{"ports": map[string]any{}, "pins": []any{}, "blocks": []any{}, "pending": false, "tc": true, "bridge": true}
	case "switchui.ctl.vendor_lookup":
		return s.vendorLookup(args)
	}
	return nil
}
