package httpserver

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/TheOriUHD/homehub/internal/api"
	"github.com/TheOriUHD/homehub/internal/store"
)

// sshServer is a real SSH server with SFTP on loopback. It serves the real
// filesystem under a temp dir, which every path below stays inside.
func sshServer(t *testing.T) (host string, port int) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
		if string(pass) != "right" {
			return nil, fmt.Errorf("denied")
		}
		return nil, nil
	}}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(conn, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for ch := range chans {
					channel, requests, err := ch.Accept()
					if err != nil {
						return
					}
					go func() {
						for req := range requests {
							_ = req.Reply(req.Type == "subsystem", nil)
							if server, err := sftp.NewServer(channel); req.Type == "subsystem" && err == nil {
								_ = server.Serve()
								return
							}
						}
					}()
				}
			}()
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return addr.IP.String(), addr.Port
}

func TestSFTPThroughTheRealRouter(t *testing.T) {
	e := newLandingEnv(t, oidcDatabase(t))
	ctx := context.Background()
	hostName, port := sshServer(t)
	host, err := e.st.CreateSSHHost(ctx, &store.SSHHost{Name: "sftp-" + uuid.NewString(), Hostname: hostName, Port: port, Username: "probe", AuthType: "password"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.vlt.Seal(ctx, store.SSHHostVaultScope, host.ID.String(), []byte("right")); err != nil {
		t.Fatal(err)
	}
	resource := "ssh/" + host.ID.String()
	base := e.srv.URL + "/api/sftp"
	root := t.TempDir()

	viewer := e.grantedUser(resource, "view")
	res, body := viewer.send(http.MethodPost, base+"/sessions", fmt.Sprintf(`{"hostId":%q}`, host.ID))
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("view is not shell: %d %s", res.StatusCode, body)
	}

	owner := e.user("")
	grant := []store.GrantSpec{{Selector: resource, Levels: []string{"view", "control", "configure"}, Effect: "allow"}}
	if err := e.st.ReplaceUserGrants(ctx, owner.ID, grant); err != nil {
		t.Fatal(err)
	}
	shell := e.signedIn(owner)
	res, body = shell.send(http.MethodPost, base+"/sessions", fmt.Sprintf(`{"hostId":%q}`, host.ID))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("connect: %d %s", res.StatusCode, body)
	}
	var session api.SftpSession
	if err := json.Unmarshal([]byte(body), &session); err != nil {
		t.Fatal(err)
	}
	if session.Fingerprint == "" || session.Manual {
		t.Fatalf("session = %+v", session)
	}
	if strings.Contains(body, "right") {
		t.Fatal("the secret came back")
	}
	url1 := base + "/sessions/" + session.Id

	// A manual connection names no host a grant could cover.
	res, body = shell.send(http.MethodPost, base+"/sessions", `{"host":"192.0.2.1","username":"x","secret":"y"}`)
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("manual on a one-host grant: %d %s", res.StatusCode, body)
	}
	// With the right to do it, loopback is still off limits.
	admin := e.grantedUser(api.ResSSHHosts, "view", "control", "configure")
	res, body = admin.send(http.MethodPost, base+"/sessions", fmt.Sprintf(`{"host":%q,"port":%d,"username":"x","secret":"right"}`, hostName, port))
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("manual to loopback: %d %s", res.StatusCode, body)
	}

	// Past the 8 MiB JSON cap, to prove the upload route streams.
	payload := bytes.Repeat([]byte("0123456789abcdef"), 1<<19)
	target := url.QueryEscape(root + "/up/big.bin")
	req := func(method, u string, r io.Reader) *http.Response {
		t.Helper()
		q, err := http.NewRequest(method, u, r)
		if err != nil {
			t.Fatal(err)
		}
		out, err := shell.client.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	up := req(http.MethodPut, url1+"/upload?path="+target, bytes.NewReader(payload))
	up.Body.Close()
	if up.StatusCode != http.StatusNoContent {
		t.Fatalf("upload: %d", up.StatusCode)
	}
	if got, _ := os.ReadFile(root + "/up/big.bin"); !bytes.Equal(got, payload) {
		t.Fatalf("stored %d of %d bytes", len(got), len(payload))
	}
	again := req(http.MethodPut, url1+"/upload?path="+target, strings.NewReader("x"))
	again.Body.Close()
	if again.StatusCode != http.StatusConflict {
		t.Fatalf("upload over a file without asking: %d", again.StatusCode)
	}

	down := req(http.MethodGet, url1+"/download?path="+target, nil)
	got, _ := io.ReadAll(down.Body)
	down.Body.Close()
	if !bytes.Equal(got, payload) {
		t.Fatalf("downloaded %d of %d bytes", len(got), len(payload))
	}
	if d := down.Header.Get("Content-Disposition"); !strings.HasPrefix(d, "attachment") {
		t.Fatalf("disposition = %q", d)
	}
	ranged, err := http.NewRequest(http.MethodGet, url1+"/download?path="+target, nil)
	if err != nil {
		t.Fatal(err)
	}
	ranged.Header.Set("Range", "bytes=16-31")
	part, err := shell.client.Do(ranged)
	if err != nil {
		t.Fatal(err)
	}
	piece, _ := io.ReadAll(part.Body)
	part.Body.Close()
	if part.StatusCode != http.StatusPartialContent || string(piece) != "0123456789abcdef" {
		t.Fatalf("range: %d %q", part.StatusCode, piece)
	}

	zipped := req(http.MethodGet, url1+"/zip?path="+url.QueryEscape(root+"/up"), nil)
	raw, _ := io.ReadAll(zipped.Body)
	zipped.Body.Close()
	if zipped.StatusCode != http.StatusOK || !bytes.HasPrefix(raw, []byte("PK")) {
		t.Fatalf("zip: %d, %d bytes", zipped.StatusCode, len(raw))
	}

	res, body = shell.send(http.MethodGet, url1+"/list?path="+url.QueryEscape(root+"/up"), "")
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "big.bin") {
		t.Fatalf("list: %d %s", res.StatusCode, body)
	}

	// Someone else's session reads as gone, on every route.
	stranger := e.grantedUser(resource, "view", "control", "configure")
	if res, _ = stranger.send(http.MethodGet, url1+"/list", ""); res.StatusCode != http.StatusNotFound {
		t.Fatalf("stranger list: %d", res.StatusCode)
	}
	if res, _ = stranger.send(http.MethodGet, url1+"/download?path="+target, ""); res.StatusCode != http.StatusNotFound {
		t.Fatalf("stranger download: %d", res.StatusCode)
	}

	// A grant taken away ends the session at the next call.
	if err := e.st.ReplaceUserGrants(ctx, owner.ID, nil); err != nil {
		t.Fatal(err)
	}
	e.engine.InvalidateAll()
	if res, _ = shell.send(http.MethodGet, url1+"/list", ""); res.StatusCode != http.StatusNotFound {
		t.Fatalf("after losing the grant: %d", res.StatusCode)
	}
}
