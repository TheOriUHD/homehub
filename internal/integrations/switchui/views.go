package switchui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

func jsonUnmarshal(raw []byte, out any) error { return json.Unmarshal(raw, out) }

// Overview is the Network app's main reading. Each part is the switch's own
// object as it came, with port numbers added next to the port names; a part
// the switch has not answered yet is nil. Every call builds fresh maps, so a
// caller may cut them down without touching the cache.
type Overview struct {
	FetchedAt  *time.Time           `json:"fetchedAt"`
	ReadAt     map[string]time.Time `json:"readAt"`
	Status     map[string]any       `json:"status"`
	Ports      []map[string]any     `json:"ports"`
	Lldp       map[string]any       `json:"lldp"`
	Vlans      map[string]any       `json:"vlans"`
	Stp        map[string]any       `json:"stp"`
	Fan        map[string]any       `json:"fan"`
	Health     map[string]any       `json:"health"`
	Optics     map[string]any       `json:"optics"`
	History    map[string]any       `json:"settingsHistory"`
	Runtime    map[string]any       `json:"runtime"`
	UplinkPort *int                 `json:"uplinkPort"`
	UplinkBy   *string              `json:"uplinkBy"`
	Pending    Pending              `json:"pending"`
	Writable   Writable             `json:"writable"`
}

// Overview reads the cache; it never calls the switch.
func (c *Conn) Overview() Overview {
	c.mu.Lock()
	readings := make(map[string]reading, len(c.readings))
	for k, v := range c.readings {
		readings[k] = v
	}
	rates := make(map[int][2]*float64, len(c.rates))
	for k, v := range c.rates {
		rates[k] = v
	}
	rateAt := c.rateAt
	c.mu.Unlock()

	o := Overview{ReadAt: map[string]time.Time{}, Ports: []map[string]any{}}
	for k, r := range readings {
		o.ReadAt[k] = r.at
	}
	if r, ok := readings["ports"]; ok {
		at := r.at
		o.FetchedAt = &at
	}
	var status *statusReading
	var ports *portsReading
	var devices *devicesReading
	if r, ok := readings["status"]; ok {
		var s statusReading
		if json.Unmarshal(r.raw, &s) == nil {
			status = &s
		}
		o.Status = decodeObject(r.raw)
		if o.Status != nil {
			temps, _ := o.Status["temperatures"].([]any)
			for _, t := range temps {
				if obj, ok := t.(map[string]any); ok {
					name, _ := obj["name"].(string)
					if n, ok := sensorPort(name); ok {
						obj["portNumber"] = n
					} else {
						obj["portNumber"] = nil
					}
				}
			}
		}
	}
	if r, ok := readings["devices"]; ok {
		var d devicesReading
		if json.Unmarshal(r.raw, &d) == nil {
			devices = &d
		}
	}
	if r, ok := readings["ports"]; ok {
		var p portsReading
		if json.Unmarshal(r.raw, &p) == nil {
			ports = &p
		}
	}
	up, by := uplink(status, ports, devices)
	if up != 0 {
		o.UplinkPort, o.UplinkBy = &up, &by
	}
	if r, ok := readings["ports"]; ok {
		body := decodeObject(r.raw)
		list, _ := body["ports"].([]any)
		clients := map[int]int{}
		if devices != nil {
			for _, d := range devices.Devices {
				if n, ok := PortNumber(d.Port); ok && !d.Gone {
					clients[n]++
				}
			}
		}
		for _, row := range list {
			obj, ok := row.(map[string]any)
			if !ok {
				continue
			}
			name, _ := obj["name"].(string)
			n, ok := PortNumber(name)
			if !ok {
				continue
			}
			obj["number"] = n
			obj["isUplink"] = n == up
			obj["clients"] = clients[n]
			obj["linkSince"] = nil
			// The newest 5 s rates, from the fine poll every 10 s.
			obj["rxBps"], obj["txBps"], obj["rateAt"] = nil, nil, nil
			if r, ok := rates[n]; ok {
				if r[0] != nil {
					obj["rxBps"] = *r[0]
				}
				if r[1] != nil {
					obj["txBps"] = *r[1]
				}
				obj["rateAt"] = rateAt
			}
			if devices != nil {
				if l, ok := devices.Links[name]; ok && l.Up && l.Since != nil {
					obj["linkSince"] = *l.Since
				}
			}
			o.Ports = append(o.Ports, obj)
		}
	}
	if r, ok := readings["lldp"]; ok {
		o.Lldp = decodeObject(r.raw)
		if o.Lldp != nil {
			numberPorts(o.Lldp["neighbors"], "localPort", "localPortNumber")
		}
	}
	if r, ok := readings["vlans"]; ok {
		o.Vlans = decodeObject(r.raw)
		if o.Vlans != nil {
			numbers := map[string]any{}
			if byPort, ok := o.Vlans["ports"].(map[string]any); ok {
				for name := range byPort {
					if n, ok := PortNumber(name); ok {
						numbers[name] = n
					}
				}
			}
			o.Vlans["portNumbers"] = numbers
		}
	}
	if r, ok := readings["stp"]; ok {
		o.Stp = decodeObject(r.raw)
		if o.Stp != nil {
			numberPorts(o.Stp["ports"], "port", "portNumber")
		}
	}
	if r, ok := readings["optics"]; ok {
		o.Optics = decodeObject(r.raw)
		if o.Optics != nil {
			numberPorts(o.Optics["modules"], "port", "portNumber")
		}
	}
	if r, ok := readings["fan"]; ok {
		o.Fan = decodeObject(r.raw)
	}
	if r, ok := readings["health"]; ok {
		o.Health = decodeObject(r.raw)
	}
	if r, ok := readings["history_list"]; ok {
		o.History = decodeObject(r.raw)
	}
	if r, ok := readings["runtime"]; ok {
		o.Runtime = decodeObject(r.raw)
		if o.Runtime != nil {
			numbers := map[string]any{}
			if byPort, ok := o.Runtime["ports"].(map[string]any); ok {
				for name := range byPort {
					if n, ok := PortNumber(name); ok {
						numbers[name] = n
					}
				}
			}
			o.Runtime["portNumbers"] = numbers
			numberPorts(o.Runtime["pins"], "port", "portNumber")
		}
	}
	o.Pending = c.Pending()
	o.Writable = c.Writable()
	return o
}

// Clients is the switch's device table: one row per MAC and VLAN, as the
// switch keeps it, with the port number, the maker (from the switch's own
// registry, asked in batches) and what the switch heard the device announce.
// A device is gone only when the switch says so (§5.17).
type Clients struct {
	FetchedAt *time.Time       `json:"fetchedAt"`
	Devices   []map[string]any `json:"devices"`
}

func (c *Conn) Clients() Clients {
	c.mu.Lock()
	r, ok := c.readings["devices"]
	vendors := make(map[string]string, len(c.vendors))
	for k, v := range c.vendors {
		vendors[k] = v
	}
	c.mu.Unlock()
	out := Clients{Devices: []map[string]any{}}
	if !ok {
		return out
	}
	var state struct {
		Aliases map[string]string `json:"aliases"`
	}
	c.readingInto("state", &state)
	aliases := map[string]string{}
	for mac, name := range state.Aliases {
		aliases[strings.ToLower(mac)] = name
	}
	at := r.at
	out.FetchedAt = &at
	body := decodeObject(r.raw)
	names := map[string]map[string]any{}
	if list, ok := body["names"].([]any); ok {
		for _, row := range list {
			if obj, ok := row.(map[string]any); ok {
				if mac, _ := obj["mac"].(string); mac != "" {
					names[strings.ToLower(mac)] = obj
				}
			}
		}
	}
	list, _ := body["devices"].([]any)
	for _, row := range list {
		obj, ok := row.(map[string]any)
		if !ok {
			continue
		}
		port, _ := obj["port"].(string)
		if n, ok := PortNumber(port); ok {
			obj["portNumber"] = n
		} else {
			obj["portNumber"] = nil
		}
		mac, _ := obj["mac"].(string)
		mac = strings.ToLower(mac)
		if v, ok := vendors[mac]; ok {
			obj["vendor"] = v
		} else {
			obj["vendor"] = nil
		}
		obj["alias"] = nil
		if a, ok := aliases[mac]; ok && a != "" {
			obj["alias"] = a
		}
		obj["ip"] = nil
		if id, ok := names[mac]; ok {
			obj["identity"] = id
			if ip, ok := id["ip"].(string); ok && ip != "" {
				obj["ip"] = ip
			}
		} else {
			obj["identity"] = nil
		}
		if _, ok := obj["gone"]; !ok {
			obj["gone"] = false
		}
		out.Devices = append(out.Devices, obj)
	}
	return out
}

// ---- problems → signals -----------------------------------------------------

// Problem is one condition on the switch worth a signal. Keys are stable for
// the same condition, so a condition seen on every sweep stays one signal.
type Problem struct {
	Key          string
	Severity     string // "info", "warning", "critical"
	Title        string
	Body         string
	ResolveTitle string
	Port         int
	Detail       map[string]any
}

const (
	downAfter    = 2 * time.Minute  // a link must stay down this long to count
	downHold     = 5 * time.Minute  // and up this long before the all-clear
	downHorizon  = 24 * time.Hour   // a port down longer than this is the new normal
	flapWindow   = 30 * time.Minute // the switch logs a flap at most every 30 min
	errorsWindow = time.Hour        // and errors at most every hour
	deniedWindow = time.Hour
)

func portLabel(n int, desc, neighbour string) string {
	label := "Port " + strconv.Itoa(n)
	switch {
	case strings.TrimSpace(desc) != "":
		label += " (" + strings.TrimSpace(desc) + ")"
	case neighbour != "":
		label += " (" + neighbour + ")"
	}
	return label
}

func num(v *float64) string {
	if v == nil {
		return "?"
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

// Problems works out the switch's open conditions from the cache and the log
// HomeHub keeps. It never calls the switch. ready is false until this
// connection has read the ports and the log once: an empty answer then would
// clear every open signal only to raise it again a minute later.
func (c *Conn) Problems(now time.Time) (problems []Problem, ready bool) {
	c.mu.Lock()
	_, havePorts := c.readings["ports"]
	if !havePorts || !c.logRead {
		c.mu.Unlock()
		return nil, false
	}
	readings := make(map[string]reading, len(c.readings))
	for k, v := range c.readings {
		readings[k] = v
	}
	recent := make([]logEntry, 0, len(c.recent))
	for _, e := range c.recent {
		recent = append(recent, e.logEntry)
	}
	c.mu.Unlock()
	sort.Slice(recent, func(i, j int) bool { return recent[i].T < recent[j].T })

	var ports portsReading
	if r, ok := readings["ports"]; ok {
		_ = json.Unmarshal(r.raw, &ports)
	}
	var status statusReading
	haveStatus := false
	if r, ok := readings["status"]; ok {
		haveStatus = json.Unmarshal(r.raw, &status) == nil
	}
	var devices *devicesReading
	if r, ok := readings["devices"]; ok {
		var d devicesReading
		if json.Unmarshal(r.raw, &d) == nil {
			devices = &d
		}
	}
	neighbours := map[int]string{}
	if r, ok := readings["lldp"]; ok {
		var l lldpReading
		if json.Unmarshal(r.raw, &l) == nil {
			for _, n := range l.Neighbors {
				if p, ok := PortNumber(n.LocalPort); ok && n.Name != "" {
					neighbours[p] = n.Name
				}
			}
		}
	}
	var statusPtr *statusReading
	if haveStatus {
		statusPtr = &status
	}
	up, _ := uplink(statusPtr, &ports, devices)
	name := c.inst.Name
	prefix := "switch:" + c.inst.ID.String() + ":"
	var out []Problem
	bad := map[string]bool{}

	// Link lost: a port that had a link in the last day, is still switched
	// on, and has been down for a while.
	desc := map[int]string{}
	for _, p := range ports.Ports {
		n, ok := PortNumber(p.Name)
		if !ok {
			continue
		}
		desc[n] = p.Description
		key := prefix + "port:" + strconv.Itoa(n) + ":down"
		var last *logEntry
		for i := range recent {
			e := &recent[i]
			if (e.Type == "link-down" || e.Type == "link-up") && e.Port == p.Name {
				last = e
			}
		}
		down := p.Enabled && !p.Up && last != nil && last.Type == "link-down" &&
			now.Sub(time.Unix(last.T, 0)) >= downAfter && now.Sub(time.Unix(last.T, 0)) < downHorizon
		if down {
			bad[key] = true
		}
		c.mu.Lock()
		if down {
			c.held[key] = now
		}
		lastBad, held := c.held[key]
		if held && !down && (!p.Enabled || now.Sub(lastBad) >= downHold) {
			delete(c.held, key)
			held = false
		}
		c.mu.Unlock()
		if !down && !held {
			continue
		}
		label := portLabel(n, p.Description, neighbours[n])
		sev := "warning"
		if n == up {
			sev = "critical"
		}
		since := ""
		if last != nil && last.Type == "link-down" {
			since = "The link went down at " + time.Unix(last.T, 0).Format("15:04") + "."
		}
		out = append(out, Problem{
			Key: key, Severity: sev, Port: n,
			Title:        fmt.Sprintf("%s: %s lost its link", name, label),
			Body:         strings.TrimSpace(since + " The port is switched on but has no link."),
			ResolveTitle: fmt.Sprintf("%s: %s has its link back", name, label),
			Detail:       map[string]any{"port": n, "uplink": n == up},
		})
	}

	lastOf := map[string]logEntry{}
	for _, e := range recent {
		age := now.Sub(time.Unix(e.T, 0))
		n, _ := PortNumber(e.Port)
		switch e.Type {
		case "link-flap":
			if age < flapWindow {
				key := prefix + "port:" + strconv.Itoa(n) + ":flap"
				out = appendOnce(out, bad, Problem{
					Key: key, Severity: "warning", Port: n,
					Title:        fmt.Sprintf("%s: %s keeps losing its link", name, portLabel(n, desc[n], neighbours[n])),
					Body:         fmt.Sprintf("The link dropped %s times in %s minutes.", num(e.Count), num(e.Minutes)),
					ResolveTitle: fmt.Sprintf("%s: %s has a steady link again", name, portLabel(n, desc[n], neighbours[n])),
					Detail:       map[string]any{"port": n},
				})
			}
		case "errors":
			if age < errorsWindow {
				key := prefix + "port:" + strconv.Itoa(n) + ":errors"
				out = appendOnce(out, bad, Problem{
					Key: key, Severity: "info", Port: n,
					Title:        fmt.Sprintf("%s: frame errors on %s", name, portLabel(n, desc[n], neighbours[n])),
					Body:         fmt.Sprintf("%s damaged and %s dropped frames in %s minutes.", num(e.Damaged), num(e.Dropped), num(e.Minutes)),
					ResolveTitle: fmt.Sprintf("%s: no new frame errors on %s", name, portLabel(n, desc[n], neighbours[n])),
					Detail:       map[string]any{"port": n},
				})
			}
		case "signin-denied":
			if age < deniedWindow {
				from := fmt.Sprint(e.From)
				out = appendOnce(out, bad, Problem{
					Key: prefix + "signin-denied:" + from, Severity: "warning",
					Title:        fmt.Sprintf("%s refused a sign-in", name),
					Body:         fmt.Sprintf("A wrong %s was tried from %s.", deniedWhat(e.Method), from),
					ResolveTitle: fmt.Sprintf("%s: no more refused sign-ins", name),
					Detail:       map[string]any{"from": from, "method": e.Method},
				})
			}
		case "temp-high", "temp-ok":
			lastOf["temp:"+e.Sensor] = e
		case "fan-stopped", "fan-ok":
			lastOf["fan:"+fmt.Sprint(e.Fan)] = e
		}
	}
	keys := make([]string, 0, len(lastOf))
	for k := range lastOf {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		e := lastOf[k]
		switch e.Type {
		case "temp-high":
			out = append(out, Problem{
				Key: prefix + "temp:" + e.Sensor, Severity: "warning",
				Title:        fmt.Sprintf("%s: %s is too hot", name, e.Sensor),
				Body:         fmt.Sprintf("It reached %s °C against its limit of %s °C.", num(e.Celsius), num(e.Limit)),
				ResolveTitle: fmt.Sprintf("%s: %s has cooled down", name, e.Sensor),
				Detail:       map[string]any{"sensor": e.Sensor},
			})
		case "fan-stopped":
			fan := fmt.Sprint(e.Fan)
			out = append(out, Problem{
				Key: prefix + "fan:" + fan, Severity: "critical",
				Title:        fmt.Sprintf("%s: the fan stopped", name),
				Body:         "The fan reports 0 rpm.",
				ResolveTitle: fmt.Sprintf("%s: the fan runs again", name),
				Detail:       map[string]any{"fan": fan},
			})
		}
	}

	if r, ok := readings["health"]; ok {
		var h healthReading
		if json.Unmarshal(r.raw, &h) == nil {
			for _, item := range h.Health.Items {
				if item.State != "problem" {
					continue
				}
				out = append(out, Problem{
					Key: prefix + "health:" + item.ID, Severity: "warning",
					Title:        fmt.Sprintf("%s self-check: %s", name, item.Title),
					Body:         item.Detail,
					ResolveTitle: fmt.Sprintf("%s self-check: %s is fine again", name, item.Title),
					Detail:       map[string]any{"item": item.ID},
				})
			}
		}
	}
	return out, true
}

func appendOnce(out []Problem, seen map[string]bool, p Problem) []Problem {
	if seen[p.Key] {
		// A later entry of the same condition replaces the earlier one.
		for i := range out {
			if out[i].Key == p.Key {
				out[i] = p
			}
		}
		return out
	}
	seen[p.Key] = true
	return append(out, p)
}

func deniedWhat(method string) string {
	switch method {
	case "apikey":
		return "API key"
	case "sso":
		return "single sign-on"
	case "password":
		return "password"
	}
	return "sign-in"
}
