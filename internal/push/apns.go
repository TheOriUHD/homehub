// Package push delivers notifications to the installed apps through Apple's
// push service (APNs), with token-based authentication: a .p8 signing key
// from the Apple Developer account, its key ID and the team ID. Nothing is
// sent unless an administrator configured the key.
package push

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Hosts of Apple's push service. The app reports which one its token is for:
// builds from Xcode get sandbox tokens, TestFlight and App Store builds
// production ones.
const (
	hostProduction = "https://api.push.apple.com"
	hostSandbox    = "https://api.sandbox.push.apple.com"
)

// Credentials authenticate HomeHub to APNs.
type Credentials struct {
	KeyID    string
	TeamID   string
	BundleID string
	Key      *ecdsa.PrivateKey
}

// ParseKey reads the .p8 file Apple hands out (a PKCS#8 P-256 key in PEM).
func ParseKey(p8 []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(p8)
	if block == nil {
		return nil, errors.New("not a .p8 key file")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("not a .p8 key file")
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok || ec.Curve.Params().BitSize != 256 {
		return nil, errors.New("the key is not an APNs signing key")
	}
	return ec, nil
}

var (
	reKeyID  = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	reBundle = regexp.MustCompile(`^[A-Za-z0-9.-]{3,155}$`)
	reToken  = regexp.MustCompile(`^[0-9a-f]{32,200}$`)
)

// ValidIDs checks the key ID and team ID (ten characters each) and the bundle ID.
func ValidIDs(keyID, teamID, bundleID string) error {
	if !reKeyID.MatchString(keyID) {
		return errors.New("the key ID is the 10-character ID shown next to the key")
	}
	if !reKeyID.MatchString(teamID) {
		return errors.New("the team ID is the 10-character ID of the developer account")
	}
	if !reBundle.MatchString(bundleID) {
		return errors.New("the bundle ID looks wrong")
	}
	return nil
}

// NormalizeToken lowercases a device token given as hex and checks it.
func NormalizeToken(t string) (string, bool) {
	t = strings.ToLower(strings.TrimSpace(t))
	return t, reToken.MatchString(t)
}

// Message is one notification.
type Message struct {
	Title    string
	Body     string
	ThreadID string // groups notifications of one source on the lock screen
	Link     string // web path the app opens, e.g. /signals
	Urgent   bool   // time-sensitive: breaks through Focus
	Collapse string // replaces an earlier notification with the same id
}

// ErrGone means the token no longer belongs to an installed app.
var ErrGone = errors.New("push token is no longer valid")

// ErrNotConfigured means no APNs key was set up.
var ErrNotConfigured = errors.New("push is not configured")

// Client sends to APNs.
type Client struct {
	http *http.Client
	// hosts by environment; variables so tests can point at a fake server
	hosts map[string]string

	mu       sync.Mutex
	jwt      string
	jwtFor   string
	jwtSince time.Time
}

// NewClient builds a client. Go's transport speaks HTTP/2 to APNs on its own.
func NewClient() *Client {
	return &Client{
		http:  &http.Client{Timeout: 30 * time.Second},
		hosts: map[string]string{"production": hostProduction, "sandbox": hostSandbox},
	}
}

// providerToken returns the signed JWT, renewed every 40 minutes (Apple
// rejects tokens older than an hour and ones renewed more than every 20).
func (c *Client) providerToken(cr Credentials, force bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := cr.KeyID + "/" + cr.TeamID
	if !force && c.jwt != "" && c.jwtFor == id && time.Since(c.jwtSince) < 40*time.Minute {
		return c.jwt, nil
	}
	now := time.Now()
	enc := base64.RawURLEncoding
	head, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": cr.KeyID})
	claims, _ := json.Marshal(map[string]any{"iss": cr.TeamID, "iat": now.Unix()})
	unsigned := enc.EncodeToString(head) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(unsigned))
	r, s, err := ecdsa.Sign(rand.Reader, cr.Key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	c.jwt, c.jwtFor, c.jwtSince = unsigned+"."+enc.EncodeToString(sig), id, now
	return c.jwt, nil
}

// Payload builds the JSON body Apple receives.
func Payload(m Message) []byte {
	title, body := clip(m.Title, 180), clip(m.Body, 1500)
	aps := map[string]any{
		"alert": map[string]string{"title": title, "body": body},
		"sound": "default",
	}
	if m.ThreadID != "" {
		aps["thread-id"] = m.ThreadID
	}
	if m.Urgent {
		aps["interruption-level"] = "time-sensitive"
	}
	out := map[string]any{"aps": aps}
	if m.Link != "" {
		out["link"] = m.Link
	}
	b, _ := json.Marshal(out)
	return b
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && (s[cut]&0xC0) == 0x80 { // do not split a UTF-8 sequence
		cut--
	}
	return strings.TrimSpace(s[:cut]) + "…"
}

// Send delivers one message to one device token.
func (c *Client) Send(ctx context.Context, cr Credentials, env, token string, m Message) error {
	host, ok := c.hosts[env]
	if !ok {
		host = c.hosts["production"]
	}
	body := Payload(m)
	for attempt := 0; attempt < 2; attempt++ {
		jwt, err := c.providerToken(cr, attempt > 0)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, host+"/3/device/"+token, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("authorization", "bearer "+jwt)
		req.Header.Set("apns-topic", cr.BundleID)
		req.Header.Set("apns-push-type", "alert")
		req.Header.Set("apns-priority", "10")
		req.Header.Set("apns-expiration", fmt.Sprint(time.Now().Add(24*time.Hour).Unix()))
		if m.Collapse != "" {
			req.Header.Set("apns-collapse-id", clip(m.Collapse, 64))
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return err
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return nil
		}
		var why struct {
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(raw, &why)
		switch {
		case resp.StatusCode == http.StatusGone,
			why.Reason == "BadDeviceToken", why.Reason == "Unregistered", why.Reason == "DeviceTokenNotForTopic":
			return ErrGone
		case why.Reason == "ExpiredProviderToken" && attempt == 0:
			continue // sign a fresh token and try once more
		}
		return fmt.Errorf("APNs %d %s", resp.StatusCode, why.Reason)
	}
	return errors.New("APNs refused the signing key")
}
