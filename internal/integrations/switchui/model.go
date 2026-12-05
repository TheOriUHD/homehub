package switchui

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The switch names its ports lan1…lan6 in the backend, TE1…TE6 in some
// arguments, and "Port 1"… in its UI (§5.18). HomeHub keys everything by
// the number.
var portName = regexp.MustCompile(`^(?i:lan|te|port\s*)([0-9]{1,2})$`)

// PortNumber turns "lan3", "TE3", "Port 3" or "3" into 3.
func PortNumber(name string) (int, bool) {
	name = strings.TrimSpace(name)
	if n, err := strconv.Atoi(name); err == nil && n > 0 && n < 100 {
		return n, true
	}
	m := portName.FindStringSubmatch(name)
	if m == nil {
		return 0, false
	}
	n, _ := strconv.Atoi(m[1])
	return n, n > 0
}

// sensorPort finds the port a temperature sensor belongs to: "Port 5
// module", "Port 1 PHY", "Port 5 module PHY".
var sensorPortRe = regexp.MustCompile(`^Port ([0-9]{1,2})\b`)

func sensorPort(name string) (int, bool) {
	m := sensorPortRe.FindStringSubmatch(strings.TrimSpace(name))
	if m == nil {
		return 0, false
	}
	n, _ := strconv.Atoi(m[1])
	return n, n > 0
}

// The typed views below hold only what HomeHub's own logic reads. Pages get
// the switch's objects as they came (see Overview), so a field the switch
// adds later reaches the frontend without a change here.

type statusReading struct {
	Hostname    string `json:"hostname"`
	Description string `json:"description"`
	Model       string `json:"model"`
	Mac         string `json:"mac"`
	Release     struct {
		Revision    string `json:"revision"`
		Description string `json:"description"`
	} `json:"release"`
	Uptime       float64 `json:"uptime"`
	Temperatures []struct {
		Name    string   `json:"name"`
		Celsius *float64 `json:"celsius"`
		Max     *float64 `json:"max"`
	} `json:"temperatures"`
	Fans []struct {
		Name string   `json:"name"`
		RPM  *float64 `json:"rpm"`
	} `json:"fans"`
	Management struct {
		IP      string `json:"ip"`
		Vlan    int    `json:"vlan"`
		Gateway string `json:"gateway"`
	} `json:"management"`
}

type portReading struct {
	Name        string   `json:"name"`
	Media       string   `json:"media"`
	Enabled     bool     `json:"enabled"`
	Up          bool     `json:"up"`
	Speed       *float64 `json:"speed"`
	Description string   `json:"description"`
}

type portsReading struct {
	Ports []portReading `json:"ports"`
}

type deviceReading struct {
	Mac  string `json:"mac"`
	Vlan int    `json:"vlan"`
	Port string `json:"port"`
	Last int64  `json:"last"`
	Gone bool   `json:"gone"`
}

type devicesReading struct {
	Devices []deviceReading `json:"devices"`
	Links   map[string]struct {
		Up    bool     `json:"up"`
		Speed *float64 `json:"speed"`
		Since *int64   `json:"since"`
	} `json:"links"`
	Names []struct {
		Mac string `json:"mac"`
		IP  string `json:"ip"`
	} `json:"names"`
}

type historyReading struct {
	Ports   []string `json:"ports"`
	Step    int      `json:"step"`
	Samples []struct {
		T    int64      `json:"t"`
		Rx   []*float64 `json:"rx"`
		Tx   []*float64 `json:"tx"`
		CPU  *float64   `json:"cpu"`
		Mem  *float64   `json:"mem"`
		Temp *float64   `json:"temp"`
	} `json:"samples"`
}

type fanReading struct {
	Present bool `json:"present"`
	State   *struct {
		Duty *float64 `json:"duty"`
	} `json:"state"`
}

type healthReading struct {
	Health struct {
		At    int64 `json:"at"`
		Items []struct {
			ID     string `json:"id"`
			Title  string `json:"title"`
			State  string `json:"state"`
			Detail string `json:"detail"`
		} `json:"items"`
	} `json:"health"`
}

type lldpReading struct {
	Neighbors []struct {
		LocalPort string `json:"localPort"`
		Name      string `json:"name"`
	} `json:"neighbors"`
}

// logEntry is the part of a log or event entry that identifies it.
type logEntry struct {
	T       int64    `json:"t"`
	Type    string   `json:"type"`
	Port    string   `json:"port"`
	Mac     string   `json:"mac"`
	User    string   `json:"user"`
	From    any      `json:"from"`
	Sensor  string   `json:"sensor"`
	Fan     any      `json:"fan"`
	Vlan    any      `json:"vlan"`
	Version any      `json:"version"`
	Celsius *float64 `json:"celsius"`
	Limit   *float64 `json:"limit"`
	Count   *float64 `json:"count"`
	Minutes *float64 `json:"minutes"`
	Damaged *float64 `json:"damaged"`
	Dropped *float64 `json:"dropped"`
	Method  string   `json:"method"`
}

// dedupKey is the identity of an entry across re-reads (§4.3.4): what the
// switch rewrites in place (count, until, what) is left out, so a rewrite
// lands on the same row. Sensor, fan, VLAN and version tell apart two entries
// of one type in the same second.
func (e logEntry) dedupKey() string {
	part := func(v any) string {
		if v == nil {
			return ""
		}
		switch x := v.(type) {
		case string:
			return x
		case float64:
			return strconv.FormatFloat(x, 'f', -1, 64)
		}
		raw, _ := json.Marshal(v)
		return string(raw)
	}
	return strings.Join([]string{
		strconv.FormatInt(e.T, 10), e.Type, e.Port, strings.ToLower(e.Mac), e.User, part(e.From),
		e.Sensor, part(e.Fan), part(e.Vlan), part(e.Version),
	}, "|")
}

// decodeObject decodes a reading into a fresh map, so a caller may change it
// without touching the shared copy.
func decodeObject(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

// numberPorts adds field+"Number" next to every object's port-name field in
// a list.
func numberPorts(list any, field, numberField string) {
	rows, _ := list.([]any)
	for _, row := range rows {
		obj, ok := row.(map[string]any)
		if !ok {
			continue
		}
		name, _ := obj[field].(string)
		if n, ok := PortNumber(name); ok {
			obj[numberField] = n
		} else {
			obj[numberField] = nil
		}
	}
}

// gatewayPort is the port where the gateway's MAC was learned, found
// through the address the switch heard it announce: the definition the
// switch's MCP and its MQTT link use (§4.5.5).
func gatewayPort(status *statusReading, devices *devicesReading) (int, string) {
	if status == nil || devices == nil || status.Management.Gateway == "" {
		return 0, ""
	}
	mac := macOfIP(devices, status.Management.Gateway)
	if mac == "" {
		return 0, ""
	}
	best := 0
	for _, d := range devices.Devices {
		if d.Gone || strings.ToLower(d.Mac) != mac {
			continue
		}
		if n, ok := PortNumber(d.Port); ok && (best == 0 || d.Vlan == status.Management.Vlan) {
			best = n
		}
	}
	return best, mac
}

// macOfIP is the MAC the switch heard announce an address.
func macOfIP(devices *devicesReading, ip string) string {
	if devices == nil || ip == "" {
		return ""
	}
	for _, n := range devices.Names {
		if n.IP == ip {
			return strings.ToLower(n.Mac)
		}
	}
	return ""
}

// portOfMac is the port a MAC was learned on most recently.
func portOfMac(devices *devicesReading, mac string) int {
	if devices == nil || mac == "" {
		return 0
	}
	best, last, gone := 0, int64(-1), true
	for _, d := range devices.Devices {
		if strings.ToLower(d.Mac) != mac {
			continue
		}
		n, ok := PortNumber(d.Port)
		if !ok {
			continue
		}
		// A row the switch still holds beats one it marked gone.
		if (gone && !d.Gone) || (gone == d.Gone && d.Last > last) {
			best, last, gone = n, d.Last, d.Gone
		}
	}
	return best
}

// busiestPort is the switch UI's uplink: the linked port with the most
// learned MACs, when two or more ports have any.
func busiestPort(ports *portsReading, devices *devicesReading) int {
	if devices == nil {
		return 0
	}
	up := map[int]bool{}
	if ports != nil {
		for _, p := range ports.Ports {
			if n, ok := PortNumber(p.Name); ok && p.Up {
				up[n] = true
			}
		}
	}
	macs := map[int]int{}
	for _, d := range devices.Devices {
		if n, ok := PortNumber(d.Port); ok && !d.Gone && up[n] {
			macs[n]++
		}
	}
	if len(macs) < 2 {
		return 0
	}
	keys := make([]int, 0, len(macs))
	for n := range macs {
		keys = append(keys, n)
	}
	sort.Ints(keys)
	best := keys[0]
	for _, n := range keys {
		if macs[n] > macs[best] {
			best = n
		}
	}
	return best
}

// uplink works out which port leads to the gateway, from the switch's own
// data (§5.18): the gateway's port; failing that, the busiest port.
func uplink(status *statusReading, ports *portsReading, devices *devicesReading) (int, string) {
	if n, _ := gatewayPort(status, devices); n != 0 {
		return n, "gateway"
	}
	if n := busiestPort(ports, devices); n != 0 {
		return n, "most-devices"
	}
	return 0, ""
}
