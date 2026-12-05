package api

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/integrations/switchui"
	"github.com/TheOriUHD/homehub/internal/store"
)

// The Network app's switch. Overview and clients come from the driver's
// cache, events and traffic from HomeHub's own store, so the history stays
// readable while the switch is offline. Nothing here calls the switch.

// switchMaxPorts bounds the port numbers checked for grants.
const switchMaxPorts = 64

// switchScope resolves an instance and what the caller may see of it: the
// whole switch, or some of its ports.
type switchScope struct {
	resource string
	whole    bool
	ports    map[int]bool
}

func (sc switchScope) port(n int) bool { return sc.whole || sc.ports[n] }

func (sc switchScope) portList() []int16 {
	out := make([]int16, 0, len(sc.ports))
	for n := range sc.ports {
		out = append(out, int16(n))
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (s *Server) switchScope(ctx context.Context, instID uuid.UUID) (*httpctx.Identity, switchScope, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, switchScope{}, ErrUnauthenticated
	}
	row, err := s.store.GetIntegration(ctx, instID)
	if err != nil || row.Type != switchui.TypeID {
		return id, switchScope{}, store.ErrNotFound
	}
	resource := row.Type + "/" + instID.String()
	if !s.visibleUnder(ctx, id, resource) {
		return id, switchScope{}, store.ErrNotFound
	}
	can := s.viewer(ctx, id)
	sc := switchScope{resource: resource, whole: can(resource), ports: map[int]bool{}}
	for n := 1; n <= switchMaxPorts; n++ {
		if sc.whole || can(switchui.PortResource(resource, n)) {
			sc.ports[n] = true
		}
	}
	return id, sc, nil
}

func (s *Server) switchConn(ctx context.Context, instID uuid.UUID) (*switchui.Conn, switchScope, error) {
	_, sc, err := s.switchScope(ctx, instID)
	if err != nil {
		return nil, sc, err
	}
	conn, err := s.integrations.Connection(instID)
	if err != nil {
		return nil, sc, err
	}
	typed, ok := conn.(*switchui.Conn)
	if !ok {
		return nil, sc, store.ErrNotFound
	}
	return typed, sc, nil
}

func intField(obj map[string]any, key string) (int, bool) {
	switch v := obj[key].(type) {
	case int:
		return v, true
	case float64:
		return int(v), true
	}
	return 0, false
}

// keepPorts cuts a list of switch objects to the visible ports.
func keepPorts(list any, field string, sc switchScope) []any {
	rows, _ := list.([]any)
	out := make([]any, 0, len(rows))
	for _, row := range rows {
		obj, ok := row.(map[string]any)
		if !ok {
			continue
		}
		if n, ok := intField(obj, field); ok && sc.port(n) {
			out = append(out, obj)
		} else if !ok && sc.whole {
			out = append(out, obj)
		}
	}
	return out
}

// switchOverviewView cuts a freshly built overview to what the caller may
// see. Anything that spans ports needs view on the whole switch.
func switchOverviewView(o switchui.Overview, sc switchScope) switchui.Overview {
	ports := o.Ports[:0:0]
	for _, p := range o.Ports {
		if n, ok := intField(p, "number"); ok && sc.port(n) {
			ports = append(ports, p)
		}
	}
	o.Ports = ports
	if o.Lldp != nil {
		o.Lldp["neighbors"] = keepPorts(o.Lldp["neighbors"], "localPortNumber", sc)
	}
	if o.Optics != nil {
		o.Optics["modules"] = keepPorts(o.Optics["modules"], "portNumber", sc)
	}
	if o.UplinkPort != nil && !sc.port(*o.UplinkPort) {
		o.UplinkPort, o.UplinkBy = nil, nil
	}
	if !sc.whole {
		o.Status, o.Vlans, o.Stp, o.Fan, o.Health, o.History, o.Runtime = nil, nil, nil, nil, nil, nil, nil
	}
	o.Pending = switchPendingView(o.Pending, sc)
	return o
}

// switchPendingView shows a change to a port-only grant only when it is
// about one of its ports.
func switchPendingView(p switchui.Pending, sc switchScope) switchui.Pending {
	if sc.whole {
		return p
	}
	seen := func(ch *switchui.Change) *switchui.Change {
		if ch == nil || ch.Port == nil || !sc.port(*ch.Port) {
			return nil
		}
		return ch
	}
	return switchui.Pending{Change: seen(p.Change), Last: seen(p.Last)}
}

func (s *Server) SwitchOverview(ctx context.Context, req SwitchOverviewRequestObject) (SwitchOverviewResponseObject, error) {
	conn, sc, err := s.switchConn(ctx, req.Id)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case monitorMissing(err):
		return SwitchOverview404JSONResponse{notFoundErr("instance")}, nil
	case err != nil:
		return SwitchOverview502JSONResponse{monitorErr(err)}, nil
	}
	out, err := reshape[SwitchOverview](switchOverviewView(conn.Overview(), sc))
	if err != nil {
		return nil, err
	}
	return SwitchOverview200JSONResponse(out), nil
}

func (s *Server) SwitchClients(ctx context.Context, req SwitchClientsRequestObject) (SwitchClientsResponseObject, error) {
	conn, sc, err := s.switchConn(ctx, req.Id)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case monitorMissing(err):
		return SwitchClients404JSONResponse{notFoundErr("instance")}, nil
	case err != nil:
		return SwitchClients502JSONResponse{monitorErr(err)}, nil
	}
	clients := conn.Clients()
	devices := clients.Devices[:0:0]
	for _, d := range clients.Devices {
		n, ok := intField(d, "portNumber")
		if (ok && sc.port(n)) || (!ok && sc.whole) {
			devices = append(devices, d)
		}
	}
	clients.Devices = devices
	out, err := reshape[SwitchClients](clients)
	if err != nil {
		return nil, err
	}
	return SwitchClients200JSONResponse(out), nil
}

func switchCursor(t time.Time, id int64) string {
	return strconv.FormatInt(t.UnixMicro(), 10) + "." + strconv.FormatInt(id, 10)
}

func parseSwitchCursor(raw string) (time.Time, int64, error) {
	a, b, ok := strings.Cut(raw, ".")
	if !ok {
		return time.Time{}, 0, errors.New("bad cursor")
	}
	micro, err1 := strconv.ParseInt(a, 10, 64)
	id, err2 := strconv.ParseInt(b, 10, 64)
	if err1 != nil || err2 != nil {
		return time.Time{}, 0, errors.New("bad cursor")
	}
	return time.UnixMicro(micro), id, nil
}

func (s *Server) SwitchEvents(ctx context.Context, req SwitchEventsRequestObject) (SwitchEventsResponseObject, error) {
	_, sc, err := s.switchScope(ctx, req.Id)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case err != nil:
		return SwitchEvents404JSONResponse{notFoundErr("instance")}, nil
	}
	q := store.SwitchEntryQuery{Limit: 200, AllPorts: sc.whole, Instance: sc.whole, Ports: sc.portList()}
	if req.Params.Limit != nil {
		q.Limit = *req.Params.Limit
	}
	if req.Params.Since != nil {
		q.Since = time.Unix(*req.Params.Since, 0)
	}
	if req.Params.Types != nil {
		for _, t := range strings.Split(*req.Params.Types, ",") {
			if t = strings.TrimSpace(t); t != "" {
				q.Types = append(q.Types, t)
			}
		}
	}
	if req.Params.Stream != nil {
		q.Streams = []string{string(*req.Params.Stream)}
	}
	if req.Params.Cursor != nil && *req.Params.Cursor != "" {
		t, id, err := parseSwitchCursor(*req.Params.Cursor)
		if err != nil {
			return SwitchEvents400JSONResponse{BadRequestJSONResponse(errBody("bad_cursor", "the cursor is not one this API gave out"))}, nil
		}
		q.BeforeT, q.BeforeID = &t, id
	}
	rows, err := s.store.ListSwitchEntries(ctx, req.Id, q)
	if err != nil {
		return nil, err
	}
	out := SwitchEvents{Entries: make([]SwitchEntry, 0, len(rows))}
	for _, r := range rows {
		var entry SwitchObject
		if err := json.Unmarshal(r.Entry, &entry); err != nil {
			continue
		}
		e := SwitchEntry{Seq: r.ID, Stream: SwitchEntryStream(r.Stream), T: r.T.Unix(), Type: r.Type, Entry: entry}
		if r.Port != nil {
			n := int(*r.Port)
			e.PortNumber = &n
		}
		out.Entries = append(out.Entries, e)
	}
	if len(rows) == q.Limit {
		last := rows[len(rows)-1]
		cursor := switchCursor(last.T, last.ID)
		out.NextCursor = &cursor
	}
	return SwitchEvents200JSONResponse(out), nil
}

var switchRanges = map[string]struct {
	span, step time.Duration
	rollup     string
}{
	"15m": {15 * time.Minute, 5 * time.Second, ""},
	"1h":  {time.Hour, 15 * time.Second, ""},
	"1d":  {24 * time.Hour, 5 * time.Minute, "5m"},
}

func (s *Server) SwitchTraffic(ctx context.Context, req SwitchTrafficRequestObject) (SwitchTrafficResponseObject, error) {
	_, sc, err := s.switchScope(ctx, req.Id)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case err != nil:
		return SwitchTraffic404JSONResponse{notFoundErr("instance")}, nil
	}
	rangeName := "1h"
	if req.Params.Range != nil {
		rangeName = string(*req.Params.Range)
	}
	rg, ok := switchRanges[rangeName]
	if !ok {
		return SwitchTraffic400JSONResponse{BadRequestJSONResponse(errBody("bad_range", "range is one of 15m, 1h, 1d"))}, nil
	}
	var ports []int
	if req.Params.Port == nil || *req.Params.Port == "" || *req.Params.Port == "all" {
		for n := range sc.ports {
			ports = append(ports, n)
		}
	} else {
		n, ok := switchui.PortNumber(*req.Params.Port)
		if !ok {
			return SwitchTraffic400JSONResponse{BadRequestJSONResponse(errBody("bad_port", "port is a port number or all"))}, nil
		}
		if !sc.port(n) {
			return SwitchTraffic404JSONResponse{notFoundErr("port")}, nil
		}
		ports = []int{n}
	}
	sort.Ints(ports)
	byResource := map[string]int{}
	resources := make([]string, 0, len(ports))
	for _, n := range ports {
		res := switchui.PortResource(sc.resource, n)
		byResource[res] = n
		resources = append(resources, res)
	}
	to := time.Now()
	from := to.Add(-rg.span)
	rows, err := s.store.MetricBuckets(ctx, resources, []string{"rx_bps", "tx_bps"}, from, to, rg.step, rg.rollup)
	if err != nil {
		return nil, err
	}
	type key struct {
		port int
		t    int64
	}
	points := map[key]*SwitchTrafficPoint{}
	seen := map[int]bool{}
	for _, r := range rows {
		n := byResource[r.Resource]
		k := key{n, r.TS.Unix()}
		p, ok := points[k]
		if !ok {
			p = &SwitchTrafficPoint{T: k.t}
			points[k] = p
		}
		v := r.Avg
		if r.Metric == "rx_bps" {
			p.Rx = &v
		} else {
			p.Tx = &v
		}
		seen[n] = true
	}
	out := SwitchTraffic{Range: rangeName, Step: int(rg.step / time.Second)}
	for _, n := range ports {
		if !seen[n] {
			continue
		}
		var list []SwitchTrafficPoint
		for k, p := range points {
			if k.port == n {
				list = append(list, *p)
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].T < list[j].T })
		out.Series = append(out.Series, struct {
			Points []SwitchTrafficPoint `json:"points"`
			Port   int                  `json:"port"`
		}{Points: list, Port: n})
	}
	out.System = []SwitchSystemPoint{}
	if sc.whole {
		sys, err := s.store.MetricBuckets(ctx, []string{sc.resource}, []string{"cpu_pct", "mem_pct", "temperature"}, from, to, rg.step, rg.rollup)
		if err != nil {
			return nil, err
		}
		byT := map[int64]*SwitchSystemPoint{}
		for _, r := range sys {
			t := r.TS.Unix()
			p, ok := byT[t]
			if !ok {
				p = &SwitchSystemPoint{T: t}
				byT[t] = p
			}
			v := r.Avg
			switch r.Metric {
			case "cpu_pct":
				p.Cpu = &v
			case "mem_pct":
				p.Mem = &v
			case "temperature":
				p.Temp = &v
			}
		}
		for _, p := range byT {
			out.System = append(out.System, *p)
		}
		sort.Slice(out.System, func(i, j int) bool { return out.System[i].T < out.System[j].T })
	}
	if out.Series == nil {
		out.Series = []struct {
			Points []SwitchTrafficPoint `json:"points"`
			Port   int                  `json:"port"`
		}{}
	}
	return SwitchTraffic200JSONResponse(out), nil
}
