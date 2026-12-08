package grab

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

// The owner's Reddit login for the downloader: the cookies of a signed-in
// browser session, sealed in the vault. They are only ever sent to Reddit.

// SecretStore is the slice of the vault the login needs.
type SecretStore interface {
	Seal(ctx context.Context, scope, name string, plaintext []byte) error
	Open(ctx context.Context, scope, name string) ([]byte, error)
	Delete(ctx context.Context, scope, name string) error
}

const (
	redditScope = "grab"
	redditName  = "reddit-login"

	RedditOK        = "ok"
	RedditSignedOut = "signedOut"
	RedditUnknown   = "unknown"
)

// RedditLogin is what is sealed.
type RedditLogin struct {
	Cookies   string    `json:"cookies"`
	Account   string    `json:"account,omitempty"`
	Checked   string    `json:"checked"`
	CheckedAt time.Time `json:"checkedAt"`
}

// LoadRedditLogin returns the saved login; ok is false when none is saved.
func LoadRedditLogin(ctx context.Context, v SecretStore) (RedditLogin, bool) {
	raw, err := v.Open(ctx, redditScope, redditName)
	if err != nil {
		return RedditLogin{}, false
	}
	var l RedditLogin
	if json.Unmarshal(raw, &l) != nil || l.Cookies == "" {
		return RedditLogin{}, false
	}
	return l, true
}

// SaveRedditLogin seals the login.
func SaveRedditLogin(ctx context.Context, v SecretStore, l RedditLogin) error {
	raw, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return v.Seal(ctx, redditScope, redditName, raw)
}

// ForgetRedditLogin removes the login; forgetting nothing is not an error.
func ForgetRedditLogin(ctx context.Context, v SecretStore) error {
	return v.Delete(ctx, redditScope, redditName)
}

// ErrNoRedditCookies says the pasted text held no Reddit cookie.
var ErrNoRedditCookies = errors.New("no Reddit cookies found. Paste a cookies.txt export or a Cookie header from reddit.com")

// NormalizeRedditCookies checks pasted cookies and keeps only Reddit's.
func NormalizeRedditCookies(pasted string) (string, error) {
	lines := cookieLines(pasted)
	if len(lines) == 0 {
		return "", ErrNoRedditCookies
	}
	out := ""
	for _, l := range lines {
		out += l + "\n"
	}
	return out, nil
}

// CheckRedditLogin asks Reddit which account the cookies belong to. Reddit
// may refuse the question from this server; that reads as unknown, not as a
// bad login.
func CheckRedditLogin(ctx context.Context, cookies string) (account, checked string) {
	header := cookieHeader(cookieLines(cookies))
	if header == "" {
		return "", RedditSignedOut
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.reddit.com/api/me.json", nil)
	if err != nil {
		return "", RedditUnknown
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", header)
	resp, err := directClient().Do(req)
	if err != nil {
		return "", RedditUnknown
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", RedditUnknown
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return parseRedditMe(body)
}

func parseRedditMe(body []byte) (string, string) {
	var me struct {
		Data *struct {
			Name string `json:"name"`
		} `json:"data"`
		Name string `json:"name"`
	}
	if json.Unmarshal(body, &me) != nil {
		return "", RedditUnknown
	}
	if me.Data != nil && me.Data.Name != "" {
		return me.Data.Name, RedditOK
	}
	if me.Name != "" {
		return me.Name, RedditOK
	}
	return "", RedditSignedOut // {} is Reddit's answer to a logged-out session
}
