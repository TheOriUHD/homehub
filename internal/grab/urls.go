// Package grab is the link downloader: paste links from anywhere, get the
// highest-quality file back in a form a phone can keep.
//
// The engines (yt-dlp for video and audio, gallery-dl for image posts) run
// dropped to an unprivileged user and reach the network only through the
// guarded proxy in proxy.go, so a pasted link can never make HomeHub fetch
// from loopback, the LAN or a cloud metadata address, redirects included.
package grab

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// MaxLinksPerRequest bounds one paste. A person pasting a whole message
// thread is fine; a megabyte of text is not.
const MaxLinksPerRequest = 100

// MaxURLLength is the longest link accepted. Signed CDN links run long.
const MaxURLLength = 4096

var (
	// A scheme link, up to whitespace or a character that cannot be in one.
	reScheme = regexp.MustCompile(`(?i)https?://[^\s<>"'` + "`" + `\x{201C}\x{201D}\x{2018}\x{2019}]+`)
	// A bare "host.tld/path" with no scheme, as copied from an address bar.
	reBare = regexp.MustCompile(`(?i)(?:^|[\s(<"'\[])((?:www\.|m\.|old\.|mobile\.)?(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}/[^\s<>"'` + "`" + `]+)`)
)

// ExtractURLs finds every http(s) link in a blob of pasted text, in order,
// without duplicates, so a paste of a chat message or a list of lines both
// work. Links without a scheme ("x.com/user/status/1") get https.
func ExtractURLs(text string) []string {
	type hit struct {
		pos int
		url string
	}
	var hits []hit
	taken := reScheme.FindAllStringIndex(text, -1)
	for _, m := range taken {
		hits = append(hits, hit{m[0], trimLink(text[m[0]:m[1]])})
	}
	for _, m := range reBare.FindAllStringSubmatchIndex(text, -1) {
		start, end := m[2], m[3]
		inside := false
		for _, t := range taken {
			if start >= t[0] && start < t[1] {
				inside = true
				break
			}
		}
		if !inside {
			hits = append(hits, hit{start, "https://" + trimLink(text[start:end])})
		}
	}
	// Order by position (the two passes interleave).
	for i := 1; i < len(hits); i++ {
		for j := i; j > 0 && hits[j].pos < hits[j-1].pos; j-- {
			hits[j], hits[j-1] = hits[j-1], hits[j]
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, h := range hits {
		if h.url == "" || seen[h.url] {
			continue
		}
		seen[h.url] = true
		out = append(out, h.url)
	}
	return out
}

// trimLink drops the punctuation that follows a link in prose, keeping a
// closing bracket when the link itself holds the matching opener (Wikipedia).
func trimLink(s string) string {
	for len(s) > 0 {
		last := s[len(s)-1]
		switch last {
		case '.', ',', ';', ':', '!', '?', '\'', '"', '*', '>':
			s = s[:len(s)-1]
			continue
		case ')':
			if strings.Count(s, "(") >= strings.Count(s, ")") {
				return s
			}
			s = s[:len(s)-1]
			continue
		case ']':
			if strings.Count(s, "[") >= strings.Count(s, "]") {
				return s
			}
			s = s[:len(s)-1]
			continue
		}
		break
	}
	return s
}

// ErrBadURL is the reason a link was refused, safe to show the person.
var ErrBadURL = errors.New("not a valid link")

// CleanURL checks a link and returns its canonical string: http or https
// only, no embedded credentials, a real host, and no literal address in a
// range HomeHub must not fetch from. Hostnames are checked again at dial time
// by the proxy, which is the check that cannot be raced; this one gives the
// person an immediate, readable refusal.
func CleanURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > MaxURLLength {
		return "", ErrBadURL
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", ErrBadURL
	}
	if u.User != nil {
		return "", errors.New("links with a username or password are not accepted")
	}
	host := u.Hostname()
	if host == "" || strings.ContainsAny(host, " \t") {
		return "", ErrBadURL
	}
	if ip := net.ParseIP(host); ip != nil {
		if !PublicIP(ip) {
			return "", fmt.Errorf("%s is not a public address", host)
		}
	} else if !strings.Contains(host, ".") || strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".local") || strings.HasSuffix(strings.ToLower(host), ".internal") {
		return "", errors.New("only public websites can be downloaded")
	}
	u.Fragment = ""
	return u.String(), nil
}

var cgnat = mustCIDR("100.64.0.0/10") // carrier-grade NAT, which is also where Tailscale lives

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

// PublicIP reports whether ip is an address a downloader may fetch from:
// not loopback, private (RFC 1918, unique-local), link-local (metadata
// services), carrier-grade NAT, multicast or unspecified. This is stricter
// than netguard, which deliberately lets the homelab tools reach the LAN; a
// downloader of public posts has no business there.
func PublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		if ip4[0] == 0 || ip4[0] >= 240 || cgnat.Contains(ip4) {
			return false
		}
		if ip4[0] == 192 && ip4[1] == 0 && ip4[2] == 0 { // IETF protocol assignments
			return false
		}
		if ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) { // benchmarking
			return false
		}
	}
	return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified())
}
