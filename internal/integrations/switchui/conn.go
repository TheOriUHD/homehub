package switchui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/metrics"
	"github.com/TheOriUHD/homehub/internal/store"
)

// Store is what the driver keeps in HomeHub's database: the switch's log and
// events, and what it needs to resume the metric history without gaps or
// duplicates.
type Store interface {
	UpsertSwitchEntries(ctx context.Context, integrationID uuid.UUID, entries []store.SwitchEntry) (int64, error)
	ListSwitchEntries(ctx context.Context, integrationID uuid.UUID, q store.SwitchEntryQuery) ([]store.SwitchEntry, error)
	LatestSwitchEntryTime(ctx context.Context, integrationID uuid.UUID, stream string) (time.Time, error)
	PruneSwitchEntries(ctx context.Context, before time.Time) (int64, error)
	LatestMetricTime(ctx context.Context, resource, metric string) (time.Time, error)
	MetricMinutes(ctx context.Context, resource, metric string, from time.Time) ([]time.Time, error)
	RollupMetrics(ctx context.Context, bucket string, interval time.Duration, since, until time.Time) error
}

// Retention is how long HomeHub keeps the switch's log and events.
const Retention = 30 * 24 * time.Hour

// The polling plan of §4.0. Nothing is ever polled faster.
var plan = []struct {
	name  string
	every time.Duration
}{
	{"status", 30 * time.Second},
	{"ports", 30 * time.Second},
	{"devices", 30 * time.Second},
	{"fine", 10 * time.Second},
	{"log", 30 * time.Second},
	{"events", 30 * time.Second},
	{"lldp", time.Minute},
	{"vlans", time.Minute},
	{"stp", time.Minute},
	{"fan", time.Minute},
	{"runtime", time.Minute}, // port rules, pins, blocks; read again after HomeHub changes one
	{"optics", 5 * time.Minute},
	{"health", 5 * time.Minute},
	{"history_list", 5 * time.Minute},
	{"state", 5 * time.Minute}, // device names; read again after HomeHub names one
	{"coarse", time.Hour},
	{"vendors", time.Minute},
	{"prune", time.Hour},
}

// calls maps a plan step to the switch method it reads.
var calls = map[string][2]string{
	"status":       {"switchui", "status"},
	"ports":        {"switchui", "ports"},
	"devices":      {"switchui-stats", "devices"},
	"lldp":         {"switchui", "lldp"},
	"vlans":        {"switchui", "vlans"},
	"stp":          {"switchui.ctl", "stp_status"},
	"fan":          {"switchui.ctl", "fan_status"},
	"optics":       {"switchui", "optics"},
	"health":       {"switchui.ctl", "health"},
	"history_list": {"switchui.ctl", "history_list"},
	"state":        {"switchui.ctl", "state"},
	"runtime":      {"switchui.ctl", "runtime_state"},
}

const (
	tick        = 10 * time.Second
	fineWindow  = time.Hour      // what the switch keeps at 5 s
	coarseSpan  = 24 * time.Hour // what it keeps at 1 min
	logMargin   = 3600           // sign-in entries are rewritten for up to an hour
	eventMargin = 120
	maxPending  = 100_000
	vendorBatch = 2000
	vendorRetry = 24 * time.Hour
	recentSpan  = 24 * time.Hour
)

type reading struct {
	raw json.RawMessage
	at  time.Time
}

// Conn is one switch. A single poller goroutine makes every call, on the plan
// above; Health, Collect and the pages read what it last saw.
type Conn struct {
	inst   integration.Instance
	c      *client
	store  Store
	logger *slog.Logger
	tick   time.Duration
	now    func() time.Time
	// verifyEvery spaces the re-reads after a write; keepMargin is how long
	// before the switch's undo HomeHub stops trying to keep a change.
	verifyEvery, keepMargin time.Duration

	cancel context.CancelFunc
	life   context.Context // ends with the connection; writes check on under it
	done   chan struct{}
	first  chan struct{}

	mu       sync.Mutex
	readings map[string]reading
	due      map[string]time.Time
	lastOK   time.Time
	lastErr  error
	pending  []metrics.Sample
	covered  map[int64]bool // minutes that hold a fine sample
	rollup   [2]time.Time   // a back-filled window still to roll up
	recent   map[string]storedEntry
	vendors  map[string]string
	asked    map[string]time.Time
	held     map[string]time.Time // problem key → last time it was bad
	logRead  bool                 // the log was read once on this connection
	// rates is the newest fine sample per port: rx and tx bits/s at rateAt.
	rates  map[int][2]*float64
	rateAt int64

	fineSince, coarseSince int64
	logSince, eventsSince  int64
}

type storedEntry struct {
	logEntry
	raw json.RawMessage
}

func newConn(inst integration.Instance, c *client, st Store, logger *slog.Logger) *Conn {
	if logger == nil {
		logger = slog.Default()
	}
	return &Conn{
		inst:        inst,
		c:           c,
		store:       st,
		logger:      logger.With("integration", inst.Name, "type", TypeID),
		tick:        tick,
		now:         time.Now,
		verifyEvery: 5 * time.Second,
		keepMargin:  20 * time.Second,
		done:        make(chan struct{}),
		first:       make(chan struct{}),
		readings:    map[string]reading{},
		due:         map[string]time.Time{},
		covered:     map[int64]bool{},
		recent:      map[string]storedEntry{},
		vendors:     map[string]string{},
		asked:       map[string]time.Time{},
		held:        map[string]time.Time{},
		rates:       map[int][2]*float64{},
	}
}

func (c *Conn) start() {
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel, c.life = cancel, ctx
	go c.run(ctx)
}

// Close stops the poller and waits for its call in flight.
func (c *Conn) Close() {
	if c.cancel != nil {
		c.cancel()
		<-c.done
	}
	c.c.close()
}

func (c *Conn) resource() string { return c.inst.ResourcePath() }

// PortResource is one port's RBAC path.
func PortResource(instResource string, n int) string {
	return instResource + "/port/" + strconv.Itoa(n)
}

func (c *Conn) run(ctx context.Context) {
	defer close(c.done)
	c.resume(ctx)
	firstDone := false
	for {
		c.round(ctx)
		if !firstDone {
			firstDone = true
			close(c.first)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(c.tick):
		}
	}
}

// resume picks up where HomeHub's own records end, so a restart neither
// repeats samples nor leaves out what the switch still holds.
func (c *Conn) resume(ctx context.Context) {
	now := c.now()
	c.fineSince = now.Add(-fineWindow).Unix()
	c.coarseSince = now.Add(-coarseSpan).Unix()
	if c.store == nil {
		return
	}
	if t, err := c.store.LatestMetricTime(ctx, c.resource(), "cpu_pct"); err == nil && t.Unix() > c.fineSince {
		c.fineSince = t.Unix()
	}
	if minutes, err := c.store.MetricMinutes(ctx, c.resource(), "cpu_pct", now.Add(-coarseSpan-time.Hour)); err == nil {
		for _, m := range minutes {
			c.covered[m.Unix()] = true
		}
	}
	if t, err := c.store.LatestSwitchEntryTime(ctx, c.inst.ID, "log"); err == nil && !t.IsZero() {
		c.logSince = max(t.Unix()-logMargin, 0)
	}
	if t, err := c.store.LatestSwitchEntryTime(ctx, c.inst.ID, "events"); err == nil && !t.IsZero() {
		c.eventsSince = max(t.Unix()-eventMargin, 0)
	}
	rows, err := c.store.ListSwitchEntries(ctx, c.inst.ID, store.SwitchEntryQuery{
		Since: now.Add(-recentSpan), Streams: []string{"log"}, Limit: 5000, AllPorts: true,
	})
	if err == nil {
		c.mu.Lock()
		for _, r := range rows {
			var e logEntry
			if json.Unmarshal(r.Entry, &e) == nil {
				c.recent[r.Dedup] = storedEntry{e, r.Entry}
			}
		}
		c.mu.Unlock()
	}
}

// round runs every step that is due, one call after the other. A transport
// failure ends the round: the switch is not answering, and the rest would
// only pile up behind it.
func (c *Conn) round(ctx context.Context) {
	if c.c.Revoked() || !c.c.LockedUntil().IsZero() {
		return
	}
	for _, step := range plan {
		if ctx.Err() != nil {
			return
		}
		now := c.now()
		c.mu.Lock()
		next, seen := c.due[step.name]
		c.mu.Unlock()
		if seen && now.Before(next) {
			continue
		}
		err := c.runStep(ctx, step.name)
		c.mu.Lock()
		c.due[step.name] = now.Add(step.every)
		c.mu.Unlock()
		if err == nil {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		var denied *DeniedError
		if errors.As(err, &denied) {
			continue
		}
		c.mu.Lock()
		c.lastErr = err
		c.mu.Unlock()
		if isNetErr(err) || errors.Is(err, ErrRevoked) || errors.As(err, new(*LockedOutError)) {
			return
		}
		c.logger.Warn("switch read failed", "step", step.name, "error", err)
	}
}

func (c *Conn) runStep(ctx context.Context, name string) error {
	switch name {
	case "fine":
		return c.pollFine(ctx)
	case "coarse":
		return c.pollCoarse(ctx)
	case "log":
		return c.pollEntries(ctx, "log")
	case "events":
		return c.pollEntries(ctx, "events")
	case "vendors":
		return c.pollVendors(ctx)
	case "prune":
		if c.store != nil {
			_, err := c.store.PruneSwitchEntries(ctx, c.now().Add(-Retention))
			return err
		}
		return nil
	}
	call, ok := calls[name]
	if !ok {
		return nil
	}
	var raw json.RawMessage
	if err := c.call(ctx, call[0], call[1], nil, &raw); err != nil {
		return err
	}
	c.mu.Lock()
	c.readings[name] = reading{raw: raw, at: c.now()}
	c.mu.Unlock()
	switch name {
	case "ports":
		c.recordPorts(raw)
	case "status":
		c.recordStatus(raw)
	case "devices":
		c.recordDevices(raw)
	case "fan":
		c.recordFan(raw)
	}
	return nil
}

// call is one switch call that also tracks reachability and the key's role.
func (c *Conn) call(ctx context.Context, object, method string, args map[string]any, out any) error {
	err := c.c.Call(ctx, object, method, args, out)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		c.lastOK = c.now()
		c.lastErr = nil
	}
	return err
}

// ---- metrics ----------------------------------------------------------------

func (c *Conn) add(samples ...metrics.Sample) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending = append(c.pending, samples...)
	if over := len(c.pending) - maxPending; over > 0 {
		c.pending = c.pending[over:]
	}
}

func (c *Conn) historySamples(h *historyReading, keep func(t int64) bool) []metrics.Sample {
	var out []metrics.Sample
	numbers := make([]int, len(h.Ports))
	for i, name := range h.Ports {
		numbers[i], _ = PortNumber(name)
	}
	for _, s := range h.Samples {
		if keep != nil && !keep(s.T) {
			continue
		}
		ts := time.Unix(s.T, 0)
		for i, n := range numbers {
			if n == 0 {
				continue
			}
			res := PortResource(c.resource(), n)
			if i < len(s.Rx) && s.Rx[i] != nil {
				out = append(out, metrics.Sample{Resource: res, Metric: "rx_bps", Unit: "bit/s", TS: ts, Value: *s.Rx[i]})
			}
			if i < len(s.Tx) && s.Tx[i] != nil {
				out = append(out, metrics.Sample{Resource: res, Metric: "tx_bps", Unit: "bit/s", TS: ts, Value: *s.Tx[i]})
			}
		}
		if s.CPU != nil {
			out = append(out, metrics.Sample{Resource: c.resource(), Metric: "cpu_pct", Unit: "%", TS: ts, Value: *s.CPU})
		}
		if s.Mem != nil {
			out = append(out, metrics.Sample{Resource: c.resource(), Metric: "mem_pct", Unit: "%", TS: ts, Value: *s.Mem})
		}
		if s.Temp != nil {
			out = append(out, metrics.Sample{Resource: c.resource(), Metric: "temperature", Unit: "°C", TS: ts, Value: *s.Temp})
		}
	}
	return out
}

// pollFine takes the 5-second samples the switch gathered since the last one
// HomeHub has.
func (c *Conn) pollFine(ctx context.Context) error {
	var h historyReading
	if err := c.call(ctx, "switchui-stats", "history", map[string]any{"range": "fine", "since": c.fineSince}, &h); err != nil {
		return err
	}
	newest := c.fineSince
	c.mu.Lock()
	for _, s := range h.Samples {
		newest = max(newest, s.T)
		c.covered[s.T/60*60] = true
		if s.T >= c.rateAt {
			c.rateAt = s.T
			for i, name := range h.Ports {
				if n, ok := PortNumber(name); ok {
					var r [2]*float64
					if i < len(s.Rx) {
						r[0] = s.Rx[i]
					}
					if i < len(s.Tx) {
						r[1] = s.Tx[i]
					}
					c.rates[n] = r
				}
			}
		}
	}
	c.mu.Unlock()
	c.add(c.historySamples(&h, func(t int64) bool { return t > c.fineSince })...)
	c.fineSince = newest
	return nil
}

// pollCoarse fills the minutes HomeHub missed (it was down, or the switch
// was unreachable) from the switch's 1-minute averages, which last 24 h.
func (c *Conn) pollCoarse(ctx context.Context) error {
	var h historyReading
	if err := c.call(ctx, "switchui-stats", "history", map[string]any{"range": "coarse", "since": c.coarseSince}, &h); err != nil {
		return err
	}
	complete := c.now().Add(-2 * time.Minute).Unix()
	var first, last int64
	c.mu.Lock()
	keep := map[int64]bool{}
	for _, s := range h.Samples {
		c.coarseSince = max(c.coarseSince, s.T)
		minute := s.T / 60 * 60
		if s.T > complete || c.covered[minute] {
			continue
		}
		keep[s.T] = true
		c.covered[minute] = true
		if first == 0 || s.T < first {
			first = s.T
		}
		last = max(last, s.T)
	}
	// Forget coverage the switch no longer holds.
	horizon := c.now().Add(-coarseSpan - time.Hour).Unix()
	for m := range c.covered {
		if m < horizon {
			delete(c.covered, m)
		}
	}
	if first != 0 {
		from, to := time.Unix(first, 0), time.Unix(last+60, 0)
		if c.rollup[0].IsZero() || from.Before(c.rollup[0]) {
			c.rollup[0] = from
		}
		if to.After(c.rollup[1]) {
			c.rollup[1] = to
		}
	}
	c.mu.Unlock()
	if len(keep) > 0 {
		c.add(c.historySamples(&h, func(t int64) bool { return keep[t] })...)
	}
	return nil
}

func (c *Conn) recordPorts(raw json.RawMessage) {
	var p portsReading
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	ts := c.now()
	var out []metrics.Sample
	for _, port := range p.Ports {
		n, ok := PortNumber(port.Name)
		if !ok {
			continue
		}
		res := PortResource(c.resource(), n)
		link := 0.0
		if port.Up {
			link = 1
		}
		out = append(out, metrics.Sample{Resource: res, Metric: "link", Unit: "bool", TS: ts, Value: link})
		if port.Up && port.Speed != nil {
			out = append(out, metrics.Sample{Resource: res, Metric: "speed_mbps", Unit: "Mbit/s", TS: ts, Value: *port.Speed})
		}
	}
	c.add(out...)
}

func (c *Conn) recordStatus(raw json.RawMessage) {
	var s statusReading
	if json.Unmarshal(raw, &s) != nil {
		return
	}
	ts := c.now()
	hottest := map[int]float64{}
	for _, t := range s.Temperatures {
		n, ok := sensorPort(t.Name)
		if !ok || t.Celsius == nil {
			continue
		}
		if v, seen := hottest[n]; !seen || *t.Celsius > v {
			hottest[n] = *t.Celsius
		}
	}
	var out []metrics.Sample
	for n, v := range hottest {
		out = append(out, metrics.Sample{Resource: PortResource(c.resource(), n), Metric: "temperature", Unit: "°C", TS: ts, Value: v})
	}
	if len(s.Fans) > 0 && s.Fans[0].RPM != nil {
		out = append(out, metrics.Sample{Resource: c.resource(), Metric: "fan_rpm", Unit: "rpm", TS: ts, Value: *s.Fans[0].RPM})
	}
	c.add(out...)
}

func (c *Conn) recordDevices(raw json.RawMessage) {
	var d devicesReading
	if json.Unmarshal(raw, &d) != nil {
		return
	}
	ts := c.now()
	perPort := map[int]float64{}
	total := 0.0
	for _, dev := range d.Devices {
		if dev.Gone {
			continue
		}
		total++
		if n, ok := PortNumber(dev.Port); ok {
			perPort[n]++
		}
	}
	out := []metrics.Sample{{Resource: c.resource(), Metric: "clients", Unit: "count", TS: ts, Value: total}}
	var ports portsReading
	c.mu.Lock()
	pr, ok := c.readings["ports"]
	c.mu.Unlock()
	if ok && json.Unmarshal(pr.raw, &ports) == nil {
		for _, p := range ports.Ports {
			if n, ok := PortNumber(p.Name); ok {
				out = append(out, metrics.Sample{Resource: PortResource(c.resource(), n), Metric: "clients", Unit: "count", TS: ts, Value: perPort[n]})
			}
		}
	}
	c.add(out...)
}

func (c *Conn) recordFan(raw json.RawMessage) {
	var f fanReading
	if json.Unmarshal(raw, &f) != nil || !f.Present || f.State == nil || f.State.Duty == nil {
		return
	}
	c.add(metrics.Sample{Resource: c.resource(), Metric: "fan_duty", Unit: "%", TS: c.now(), Value: *f.State.Duty})
}

// Collect hands over what the poller gathered since the last call. It never
// calls the switch itself.
func (c *Conn) Collect(ctx context.Context) ([]metrics.Sample, error) {
	c.mu.Lock()
	out := c.pending
	c.pending = nil
	window := c.rollup
	c.rollup = [2]time.Time{}
	c.mu.Unlock()
	// Samples back-filled in an earlier hand-over are stored by now; roll
	// their window up, since the regular rollup has already passed it.
	if c.store != nil && !window[0].IsZero() {
		until := c.now().Add(-2 * time.Minute).Truncate(5 * time.Minute)
		if window[1].Before(until) {
			until = window[1].Add(5 * time.Minute).Truncate(5 * time.Minute)
		}
		from := window[0].Truncate(5 * time.Minute)
		if until.After(from) {
			if err := c.store.RollupMetrics(ctx, "5m", 5*time.Minute, from, until); err != nil {
				c.logger.Warn("roll up back-filled switch samples", "error", err)
			}
			hourFrom, hourUntil := from.Truncate(time.Hour), until.Truncate(time.Hour)
			if hourUntil.After(hourFrom) {
				if err := c.store.RollupMetrics(ctx, "1h", time.Hour, hourFrom, hourUntil); err != nil {
					c.logger.Warn("roll up back-filled switch samples", "error", err)
				}
			}
		}
	}
	return out, nil
}

// ---- log and events ---------------------------------------------------------

func (c *Conn) pollEntries(ctx context.Context, stream string) error {
	since := c.logSince
	if stream == "events" {
		since = c.eventsSince
	}
	var body map[string]json.RawMessage
	if err := c.call(ctx, "switchui-stats", stream, map[string]any{"since": since}, &body); err != nil {
		return err
	}
	var list []json.RawMessage
	if err := json.Unmarshal(body[stream], &list); err != nil && len(body[stream]) > 0 {
		return fmt.Errorf("switchui-stats.%s: unexpected answer: %w", stream, err)
	}
	rows := make([]store.SwitchEntry, 0, len(list))
	newest := int64(0)
	for _, raw := range list {
		var e logEntry
		if json.Unmarshal(raw, &e) != nil || e.T <= 0 || e.Type == "" {
			continue
		}
		newest = max(newest, e.T)
		row := store.SwitchEntry{Stream: stream, T: time.Unix(e.T, 0), Type: e.Type, Dedup: e.dedupKey(), Entry: raw}
		if n, ok := PortNumber(e.Port); ok {
			p := int16(n)
			row.Port = &p
		}
		rows = append(rows, row)
	}
	if c.store != nil && len(rows) > 0 {
		if _, err := c.store.UpsertSwitchEntries(ctx, c.inst.ID, rows); err != nil {
			// Keep the cursor: the next round reads the same entries again.
			return fmt.Errorf("store the switch's %s: %w", stream, err)
		}
	}
	if stream == "log" {
		cutoff := c.now().Add(-recentSpan).Unix()
		c.mu.Lock()
		for _, r := range rows {
			var e logEntry
			_ = json.Unmarshal(r.Entry, &e)
			c.recent[r.Dedup] = storedEntry{e, r.Entry}
		}
		for k, e := range c.recent {
			if e.T < cutoff {
				delete(c.recent, k)
			}
		}
		c.logRead = true
		c.mu.Unlock()
	}
	if newest > 0 {
		margin := int64(eventMargin)
		if stream == "log" {
			margin = logMargin
		}
		next := max(newest-margin, since)
		if stream == "log" {
			c.logSince = next
		} else {
			c.eventsSince = next
		}
	}
	return nil
}

// ---- vendors ----------------------------------------------------------------

// pollVendors asks the switch for the makers of MACs HomeHub has not asked
// about, in one batch, at most once a minute (§4.0). MACs it had no answer
// for are asked again after a day, in case the owner downloads the registry.
func (c *Conn) pollVendors(ctx context.Context) error {
	c.mu.Lock()
	dr, ok := c.readings["devices"]
	c.mu.Unlock()
	if !ok {
		return nil
	}
	var d devicesReading
	if json.Unmarshal(dr.raw, &d) != nil {
		return nil
	}
	now := c.now()
	seen := map[string]bool{}
	var macs []string
	c.mu.Lock()
	for _, dev := range d.Devices {
		mac := strings.ToLower(dev.Mac)
		if mac == "" || seen[mac] {
			continue
		}
		seen[mac] = true
		if _, known := c.vendors[mac]; known {
			continue
		}
		if at, asked := c.asked[mac]; asked && now.Sub(at) < vendorRetry {
			continue
		}
		macs = append(macs, mac)
	}
	c.mu.Unlock()
	if len(macs) == 0 {
		return nil
	}
	sort.Strings(macs)
	if len(macs) > vendorBatch {
		macs = macs[:vendorBatch]
	}
	var out struct {
		Vendors map[string]string `json:"vendors"`
	}
	if err := c.call(ctx, "switchui.ctl", "vendor_lookup", map[string]any{"macs": macs}, &out); err != nil {
		return err
	}
	c.mu.Lock()
	for _, mac := range macs {
		c.asked[mac] = now
	}
	for mac, vendor := range out.Vendors {
		if vendor != "" {
			c.vendors[strings.ToLower(mac)] = vendor
		}
	}
	c.mu.Unlock()
	return nil
}
