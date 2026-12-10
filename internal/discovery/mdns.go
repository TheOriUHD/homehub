// Package discovery announces HomeHub on the local network over multicast
// DNS (Bonjour) as _homehub._tcp, so the apps find the server without an
// address typed in. It is a small responder of its own: it shares UDP 5353
// with other responders on the host (Home Assistant runs one), answers only
// for HomeHub's own names, and sends a goodbye when it stops.
package discovery

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/net/ipv4"
)

const (
	Service    = "_homehub._tcp.local."
	metaQuery  = "_services._dns-sd._udp.local."
	mdnsAddr   = "224.0.0.251:5353"
	recordTTL  = 120
	hostTTL    = 120
	cacheFlush = 1 << 15
)

// Info is what the announcement says; TXT is rebuilt for every answer, so a
// changed canonical URL shows without a restart.
type Info struct {
	Port int
	// TXT returns the key=value pairs of the TXT record.
	TXT func() []string
}

// Responder answers mDNS questions about HomeHub.
type Responder struct {
	info     Info
	logger   *slog.Logger
	instance string // "HomeHub (host)._homehub._tcp.local."
	host     string // "host.local."
	conn     *ipv4.PacketConn
	raw      net.PacketConn
	ifaces   []net.Interface
	group    *net.UDPAddr
}

// Start joins the mDNS group on the LAN interfaces and serves until ctx ends.
func Start(ctx context.Context, info Info, logger *slog.Logger) (*Responder, error) {
	hostname, _ := os.Hostname()
	hostname = strings.ToLower(strings.Split(hostname, ".")[0])
	if hostname == "" {
		hostname = "homehub"
	}
	r := &Responder{
		info:     info,
		logger:   logger,
		instance: escapeLabel("HomeHub ("+hostname+")") + "." + Service,
		host:     hostname + ".local.",
	}
	r.group, _ = net.ResolveUDPAddr("udp4", mdnsAddr)
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		err := c.Control(func(fd uintptr) {
			if serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); serr != nil {
				return
			}
			serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, soReusePort, 1)
		})
		if err != nil {
			return err
		}
		return serr
	}}
	raw, err := lc.ListenPacket(ctx, "udp4", "0.0.0.0:5353")
	if err != nil {
		return nil, err
	}
	r.raw = raw
	r.conn = ipv4.NewPacketConn(raw)
	_ = r.conn.SetControlMessage(ipv4.FlagInterface, true)
	_ = r.conn.SetMulticastTTL(255)
	_ = r.conn.SetMulticastLoopback(true)
	for _, ifi := range lanInterfaces() {
		if err := r.conn.JoinGroup(&ifi, r.group); err == nil {
			r.ifaces = append(r.ifaces, ifi)
		}
	}
	if len(r.ifaces) == 0 {
		raw.Close()
		return nil, errors.New("no LAN interface with multicast")
	}
	go r.serve(ctx)
	go r.announce(ctx)
	return r, nil
}

// lanInterfaces are the up, multicast-capable interfaces with an IPv4
// address, without loopback and container bridges.
func lanInterfaces() []net.Interface {
	all, _ := net.Interfaces()
	var out []net.Interface
	for _, ifi := range all {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		n := ifi.Name
		if strings.HasPrefix(n, "docker") || strings.HasPrefix(n, "br-") || strings.HasPrefix(n, "veth") ||
			strings.HasPrefix(n, "virbr") || strings.HasPrefix(n, "cni") || strings.HasPrefix(n, "flannel") ||
			strings.HasPrefix(n, "tailscale") || strings.HasPrefix(n, "wg") || strings.HasPrefix(n, "zt") {
			continue
		}
		if len(ipv4Of(ifi)) == 0 {
			continue
		}
		out = append(out, ifi)
	}
	return out
}

func ipv4Of(ifi net.Interface) []net.IP {
	addrs, _ := ifi.Addrs()
	var out []net.IP
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if ip4 := ipn.IP.To4(); ip4 != nil && !ip4.IsLinkLocalUnicast() {
				out = append(out, ip4)
			}
		}
	}
	return out
}

// escapeLabel makes a DNS-SD instance name one label.
func escapeLabel(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return strings.ReplaceAll(s, ".", `\.`)
}

func (r *Responder) serve(ctx context.Context) {
	go func() {
		<-ctx.Done()
		r.goodbye()
		r.raw.Close()
	}()
	buf := make([]byte, 9000)
	for {
		n, cm, src, err := r.conn.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		var q dns.Msg
		if q.Unpack(buf[:n]) != nil || q.Response || len(q.Question) == 0 {
			continue
		}
		ifi := r.ifaceFor(cm)
		if ifi == nil {
			continue
		}
		resp, unicast := r.answer(&q, *ifi)
		if resp == nil {
			continue
		}
		out, err := resp.Pack()
		if err != nil {
			continue
		}
		udpSrc, _ := src.(*net.UDPAddr)
		if unicast && udpSrc != nil {
			_, _ = r.conn.WriteTo(out, nil, udpSrc)
			continue
		}
		_, _ = r.conn.WriteTo(out, &ipv4.ControlMessage{IfIndex: ifi.Index}, r.group)
		// A legacy one-shot resolver (source port not 5353) only hears unicast.
		if udpSrc != nil && udpSrc.Port != 5353 {
			resp.Id = q.Id
			resp.Question = q.Question
			if b, err := resp.Pack(); err == nil {
				_, _ = r.conn.WriteTo(b, nil, udpSrc)
			}
		}
	}
}

func (r *Responder) ifaceFor(cm *ipv4.ControlMessage) *net.Interface {
	for i := range r.ifaces {
		if cm == nil || r.ifaces[i].Index == cm.IfIndex {
			return &r.ifaces[i]
		}
	}
	return nil
}

// answer builds the reply to the questions about HomeHub's names; nil when
// none of them is ours.
func (r *Responder) answer(q *dns.Msg, ifi net.Interface) (*dns.Msg, bool) {
	resp := &dns.Msg{}
	resp.Response, resp.Authoritative = true, true
	unicast := true
	want := map[string]bool{}
	for _, qs := range q.Question {
		if qs.Qclass&cacheFlush == 0 {
			unicast = false // any multicast question: answer to the group
		}
		name := strings.ToLower(qs.Name)
		t := qs.Qtype
		switch {
		case name == metaQuery && (t == dns.TypePTR || t == dns.TypeANY):
			resp.Answer = append(resp.Answer, &dns.PTR{Hdr: hdr(metaQuery, dns.TypePTR, recordTTL, false), Ptr: Service})
		case name == Service && (t == dns.TypePTR || t == dns.TypeANY):
			want["ptr"] = true
		case name == strings.ToLower(r.instance):
			if t == dns.TypeSRV || t == dns.TypeANY {
				want["srv"] = true
			}
			if t == dns.TypeTXT || t == dns.TypeANY {
				want["txt"] = true
			}
		case name == r.host && (t == dns.TypeA || t == dns.TypeANY):
			want["a"] = true
		}
	}
	// Known answers the asker already holds are not repeated.
	known := map[uint16]bool{}
	for _, rr := range q.Answer {
		if strings.EqualFold(rr.Header().Name, Service) && rr.Header().Rrtype == dns.TypePTR &&
			strings.EqualFold(rr.(*dns.PTR).Ptr, r.instance) && rr.Header().Ttl > recordTTL/2 {
			known[dns.TypePTR] = true
		}
	}
	if want["ptr"] && !known[dns.TypePTR] {
		resp.Answer = append(resp.Answer, r.ptr(recordTTL))
		resp.Extra = append(resp.Extra, r.srv(recordTTL), r.txt(recordTTL))
		resp.Extra = append(resp.Extra, r.a(ifi, hostTTL)...)
	}
	if want["srv"] {
		resp.Answer = append(resp.Answer, r.srv(recordTTL))
		resp.Extra = append(resp.Extra, r.a(ifi, hostTTL)...)
	}
	if want["txt"] {
		resp.Answer = append(resp.Answer, r.txt(recordTTL))
	}
	if want["a"] {
		resp.Answer = append(resp.Answer, r.a(ifi, hostTTL)...)
	}
	if len(resp.Answer) == 0 {
		return nil, false
	}
	return resp, unicast
}

func hdr(name string, t uint16, ttl uint32, flush bool) dns.RR_Header {
	class := uint16(dns.ClassINET)
	if flush {
		class |= cacheFlush
	}
	return dns.RR_Header{Name: name, Rrtype: t, Class: class, Ttl: ttl}
}

func (r *Responder) ptr(ttl uint32) dns.RR {
	return &dns.PTR{Hdr: hdr(Service, dns.TypePTR, ttl, false), Ptr: r.instance}
}

func (r *Responder) srv(ttl uint32) dns.RR {
	return &dns.SRV{Hdr: hdr(r.instance, dns.TypeSRV, ttl, true), Port: uint16(r.info.Port), Target: r.host}
}

func (r *Responder) txt(ttl uint32) dns.RR {
	txt := r.info.TXT()
	if len(txt) == 0 {
		txt = []string{""}
	}
	return &dns.TXT{Hdr: hdr(r.instance, dns.TypeTXT, ttl, true), Txt: txt}
}

func (r *Responder) a(ifi net.Interface, ttl uint32) []dns.RR {
	var out []dns.RR
	for _, ip := range ipv4Of(ifi) {
		out = append(out, &dns.A{Hdr: hdr(r.host, dns.TypeA, ttl, true), A: ip})
	}
	return out
}

// announce sends the records unasked at start (twice, a second apart, as
// RFC 6762 asks) and again every few minutes.
func (r *Responder) announce(ctx context.Context) {
	delays := []time.Duration{time.Second, time.Second}
	for i := 0; ; i++ {
		r.sendAll(recordTTL)
		d := 5 * time.Minute
		if i < len(delays) {
			d = delays[i]
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(d):
		}
	}
}

func (r *Responder) sendAll(ttl uint32) {
	for _, ifi := range r.ifaces {
		m := &dns.Msg{}
		m.Response, m.Authoritative = true, true
		m.Answer = append(m.Answer, r.ptr(ttl), r.srv(ttl), r.txt(ttl))
		m.Answer = append(m.Answer, r.a(ifi, ttl)...)
		if b, err := m.Pack(); err == nil {
			_, _ = r.conn.WriteTo(b, &ipv4.ControlMessage{IfIndex: ifi.Index}, r.group)
		}
	}
}

// goodbye tells listeners the service is gone (TTL 0).
func (r *Responder) goodbye() {
	for _, ifi := range r.ifaces {
		m := &dns.Msg{}
		m.Response, m.Authoritative = true, true
		m.Answer = []dns.RR{r.ptr(0), r.srv(0), r.txt(0)}
		if b, err := m.Pack(); err == nil {
			_, _ = r.conn.WriteTo(b, &ipv4.ControlMessage{IfIndex: ifi.Index}, r.group)
		}
	}
}
