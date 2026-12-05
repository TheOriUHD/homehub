package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func testKey(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return k, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func verifyJWT(t *testing.T, pub *ecdsa.PublicKey, jwt string) map[string]any {
	t.Helper()
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt has %d parts", len(parts))
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("jwt signature does not verify")
	}
	var head, claims map[string]any
	h, _ := base64.RawURLEncoding.DecodeString(parts[0])
	c, _ := base64.RawURLEncoding.DecodeString(parts[1])
	_ = json.Unmarshal(h, &head)
	_ = json.Unmarshal(c, &claims)
	if head["alg"] != "ES256" || head["kid"] != "ABCDEFGHIJ" {
		t.Fatalf("header %v", head)
	}
	return claims
}

func TestSendSignsAndShapesTheRequest(t *testing.T) {
	key, p8 := testKey(t)
	parsed, err := ParseKey(p8)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		claims := verifyJWT(t, &key.PublicKey, strings.TrimPrefix(r.Header.Get("authorization"), "bearer "))
		if claims["iss"] != "TEAM123456" {
			t.Errorf("iss %v", claims["iss"])
		}
		if r.URL.Path != "/3/device/abcdef0123456789abcdef0123456789" {
			t.Errorf("path %s", r.URL.Path)
		}
		if r.Header.Get("apns-topic") != "com.theoriuhd.homehub" || r.Header.Get("apns-push-type") != "alert" {
			t.Errorf("headers %v", r.Header)
		}
		body, _ := io.ReadAll(r.Body)
		var p struct {
			APS struct {
				Alert  struct{ Title, Body string }
				Thread string `json:"thread-id"`
				Level  string `json:"interruption-level"`
			} `json:"aps"`
			Link string `json:"link"`
		}
		_ = json.Unmarshal(body, &p)
		if p.APS.Alert.Title != "Door" || p.APS.Thread != "signals:aperture" || p.APS.Level != "time-sensitive" || p.Link != "/nvr/x" {
			t.Errorf("payload %s", body)
		}
		if n == 1 { // the first token is refused as expired: the client re-signs once
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"reason":"ExpiredProviderToken"}`))
		}
	}))
	defer srv.Close()
	c := NewClient()
	c.hosts = map[string]string{"production": srv.URL, "sandbox": srv.URL}
	cr := Credentials{KeyID: "ABCDEFGHIJ", TeamID: "TEAM123456", BundleID: "com.theoriuhd.homehub", Key: parsed}
	err = c.Send(context.Background(), cr, "sandbox", "abcdef0123456789abcdef0123456789", Message{
		Title: "Door", Body: "Someone at the door", ThreadID: "signals:aperture", Link: "/nvr/x", Urgent: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls %d", calls.Load())
	}
}

func TestSendReportsAGoneToken(t *testing.T) {
	_, p8 := testKey(t)
	k, _ := ParseKey(p8)
	for _, tc := range []struct {
		code   int
		reason string
	}{{410, "Unregistered"}, {400, "BadDeviceToken"}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.code)
			_, _ = w.Write([]byte(`{"reason":"` + tc.reason + `"}`))
		}))
		c := NewClient()
		c.hosts = map[string]string{"production": srv.URL}
		err := c.Send(context.Background(), Credentials{KeyID: "ABCDEFGHIJ", TeamID: "TEAM123456", BundleID: "x.y.z", Key: k},
			"production", "ab", Message{Title: "t"})
		srv.Close()
		if !errors.Is(err, ErrGone) {
			t.Fatalf("%s: got %v", tc.reason, err)
		}
	}
}

func TestPayloadClipsAndValidation(t *testing.T) {
	long := strings.Repeat("ä", 2000)
	var p struct {
		APS struct{ Alert struct{ Body string } } `json:"aps"`
	}
	if err := json.Unmarshal(Payload(Message{Title: "t", Body: long}), &p); err != nil {
		t.Fatal(err)
	}
	if b := p.APS.Alert.Body; len(b) > 1510 || !strings.HasSuffix(b, "…") {
		t.Fatalf("body not clipped: %d", len(b))
	}
	if _, ok := NormalizeToken("ABCDEF0123456789ABCDEF0123456789"); !ok {
		t.Fatal("upper-case hex token refused")
	}
	if _, ok := NormalizeToken("not-a-token"); ok {
		t.Fatal("bad token accepted")
	}
	if _, err := ParseKey([]byte("nope")); err == nil {
		t.Fatal("garbage key accepted")
	}
	if err := ValidIDs("ABCDEFGHIJ", "TEAM123456", "com.theoriuhd.homehub"); err != nil {
		t.Fatal(err)
	}
}
