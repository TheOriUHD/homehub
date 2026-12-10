package discovery

import (
	"net"
	"testing"

	"github.com/miekg/dns"
)

func testResponder() *Responder {
	return &Responder{
		info:     Info{Port: 8080, TXT: func() []string { return []string{"version=1.0", "scheme=http", "path=/"} }},
		instance: escapeLabel("HomeHub (box)") + "." + Service,
		host:     "box.local.",
	}
}

func TestBrowseGetsPTRWithSRVTXT(t *testing.T) {
	r := testResponder()
	q := new(dns.Msg)
	q.SetQuestion(Service, dns.TypePTR)
	resp, unicast := r.answer(q, net.Interface{})
	if resp == nil || unicast {
		t.Fatalf("no multicast answer: %v %v", resp, unicast)
	}
	ptr, ok := resp.Answer[0].(*dns.PTR)
	if !ok || ptr.Ptr != `HomeHub\ (box)._homehub._tcp.local.` && ptr.Ptr != "HomeHub (box)._homehub._tcp.local." {
		t.Fatalf("ptr: %v", resp.Answer[0])
	}
	var srv *dns.SRV
	var txt *dns.TXT
	for _, rr := range resp.Extra {
		switch v := rr.(type) {
		case *dns.SRV:
			srv = v
		case *dns.TXT:
			txt = v
		}
	}
	if srv == nil || srv.Port != 8080 || srv.Target != "box.local." {
		t.Fatalf("srv: %v", srv)
	}
	if txt == nil || len(txt.Txt) != 3 || txt.Txt[0] != "version=1.0" {
		t.Fatalf("txt: %v", txt)
	}
	if _, err := resp.Pack(); err != nil {
		t.Fatal(err)
	}
}

func TestOtherNamesAreIgnored(t *testing.T) {
	r := testResponder()
	q := new(dns.Msg)
	q.SetQuestion("_hap._tcp.local.", dns.TypePTR)
	if resp, _ := r.answer(q, net.Interface{}); resp != nil {
		t.Fatalf("answered someone else's service: %v", resp)
	}
	q.SetQuestion("homeassistant.local.", dns.TypeA)
	if resp, _ := r.answer(q, net.Interface{}); resp != nil {
		t.Fatalf("answered someone else's host: %v", resp)
	}
}

func TestKnownAnswerSuppression(t *testing.T) {
	r := testResponder()
	q := new(dns.Msg)
	q.SetQuestion(Service, dns.TypePTR)
	q.Answer = []dns.RR{r.ptr(recordTTL)}
	if resp, _ := r.answer(q, net.Interface{}); resp != nil {
		t.Fatalf("repeated a known answer: %v", resp)
	}
}
