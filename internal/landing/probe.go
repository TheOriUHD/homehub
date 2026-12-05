package landing

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/TheOriUHD/homehub/internal/netguard"
)

// Status is what a tile's dot shows.
type Status string

const (
	StatusUp      Status = "up"
	StatusDown    Status = "down"
	StatusUnknown Status = "unknown"
)

// SystemStatus maps an integration's status to a dot. Degraded still answers,
// so it is up; anything not yet settled is unknown.
func SystemStatus(enabled bool, status string) Status {
	if !enabled {
		return StatusUnknown
	}
	switch status {
	case "connected", "degraded":
		return StatusUp
	case "unreachable":
		return StatusDown
	}
	return StatusUnknown
}

// SystemDetail is the word a tile shows, a finer reading of the same state.
func SystemDetail(enabled bool, status string) string {
	if !enabled {
		return "disabled"
	}
	switch status {
	case "connected":
		return "online"
	case "degraded":
		return "degraded"
	case "unreachable":
		return "offline"
	}
	return "pending"
}

// ProbeDetail is SystemDetail for a probed URL.
func ProbeDetail(status Status) string {
	switch status {
	case StatusUp:
		return "online"
	case StatusDown:
		return "offline"
	}
	return "pending"
}

const (
	probeInterval    = 60 * time.Second
	probeTimeout     = 5 * time.Second
	probeConcurrency = 8
)

// Prober checks the admin-saved URLs of custom and Caddy tiles on a timer and
// keeps the answers in memory. It only ever takes URLs from the saved layout,
// never from a request, and nothing it reads goes further than the status.
type Prober struct {
	client *http.Client
	logger *slog.Logger
	wake   chan struct{}

	mu     sync.RWMutex
	status map[string]Status
}

// NewProber returns a Prober that cannot reach loopback or link-local
// addresses. LAN addresses are the point of a homelab, so they stay allowed.
func NewProber(logger *slog.Logger) *Prober {
	return newProber(logger, &http.Transport{
		DialContext:         netguard.Dialer(probeTimeout).DialContext,
		TLSHandshakeTimeout: probeTimeout,
		// Reachability only, and a LAN service with a self-signed certificate
		// is up. No credentials are ever sent to these addresses.
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		DisableKeepAlives: true,
	})
}

func newProber(logger *slog.Logger, transport http.RoundTripper) *Prober {
	return &Prober{
		client: &http.Client{
			Transport: transport,
			Timeout:   probeTimeout,
			// A redirect is already an answer, and following one could lead
			// somewhere nobody configured.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		logger: logger,
		wake:   make(chan struct{}, 1),
		status: map[string]Status{},
	}
}

// Status returns the last answer for a URL, unknown until it has one.
func (p *Prober) Status(url string) Status {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if status, ok := p.status[url]; ok {
		return status
	}
	return StatusUnknown
}

// Wake runs a pass soon, so a tile just saved does not wait a full minute.
func (p *Prober) Wake() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Run probes until ctx ends. targets is asked afresh on every pass, so a URL
// taken off the page stops being probed.
func (p *Prober) Run(ctx context.Context, targets func(context.Context) ([]string, error)) {
	ticker := time.NewTicker(probeInterval)
	defer ticker.Stop()
	for {
		urls, err := targets(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			p.logger.Error("landing probe targets", "error", err)
		} else {
			p.pass(ctx, urls)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-p.wake:
		}
	}
}

// pass probes every URL with bounded concurrency, then replaces the results
// whole, which also forgets URLs no longer on the page.
func (p *Prober) pass(ctx context.Context, urls []string) {
	results := make(map[string]Status, len(urls))
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, probeConcurrency)
	for _, url := range urls {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			status := p.probe(ctx, url)
			mu.Lock()
			results[url] = status
			mu.Unlock()
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	p.mu.Lock()
	p.status = results
	p.mu.Unlock()
}

func (p *Prober) probe(ctx context.Context, url string) Status {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return StatusUnknown
	}
	req.Header.Set("User-Agent", "HomeHub landing status")
	resp, err := p.client.Do(req)
	if err != nil {
		return classify(0, err)
	}
	_ = resp.Body.Close()
	return classify(resp.StatusCode, nil)
}

// classify turns a probe's outcome into a status. Any answer below 500 is up,
// because a site behind sign-in answers 401. An address HomeHub refuses to
// dial says nothing about the service, so it is unknown rather than down.
func classify(code int, err error) Status {
	if err != nil {
		var blocked *netguard.ErrBlocked
		if errors.As(err, &blocked) {
			return StatusUnknown
		}
		return StatusDown
	}
	if code < 500 {
		return StatusUp
	}
	return StatusDown
}
