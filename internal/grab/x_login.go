package grab

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// The owner's X login for the downloader: the cookies of a signed-in browser
// session, sealed in the vault next to the Reddit one. X shows the media of
// posts marked sensitive only to signed-in accounts, so without it those
// posts read as "no video". The cookies are only ever sent to X.

const xName = "x-login"

var xDomains = []string{"x.com", "twitter.com"}

// LoadXLogin returns the saved login; ok is false when none is saved.
func LoadXLogin(ctx context.Context, v SecretStore) (RedditLogin, bool) {
	raw, err := v.Open(ctx, redditScope, xName)
	if err != nil {
		return RedditLogin{}, false
	}
	var l RedditLogin
	if json.Unmarshal(raw, &l) != nil || l.Cookies == "" {
		return RedditLogin{}, false
	}
	return l, true
}

// SaveXLogin seals the login.
func SaveXLogin(ctx context.Context, v SecretStore, l RedditLogin) error {
	raw, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return v.Seal(ctx, redditScope, xName, raw)
}

// ForgetXLogin removes the login; forgetting nothing is not an error.
func ForgetXLogin(ctx context.Context, v SecretStore) error {
	return v.Delete(ctx, redditScope, xName)
}

// ErrNoXCookies says the pasted text held no usable X cookie.
var ErrNoXCookies = errors.New("no X login cookies found. Paste a cookies.txt export or a Cookie header from x.com with auth_token and ct0")

func xCookieLines(saved string) []string { return cookieLinesFor(saved, xDomains, ".x.com") }

func xCookie(lines []string, name string) string {
	for _, l := range lines {
		if f := strings.Split(l, "\t"); len(f) == 7 && f[5] == name {
			return f[6]
		}
	}
	return ""
}

// NormalizeXCookies checks pasted cookies and keeps only X's. auth_token is
// the session; ct0 is the CSRF token X wants alongside it.
func NormalizeXCookies(pasted string) (string, error) {
	lines := xCookieLines(pasted)
	if xCookie(lines, "auth_token") == "" || xCookie(lines, "ct0") == "" {
		return "", ErrNoXCookies
	}
	return strings.Join(lines, "\n") + "\n", nil
}

// xWebBearer is the public token X's own web app sends with every request;
// the signed-in session is the cookies, as in the browser.
const xWebBearer = "AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs%3D1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA"

// CheckXLogin asks X which account the cookies belong to, the way x.com's
// settings page does. X may refuse the question from this server; that reads
// as unknown, not as a bad login.
func CheckXLogin(ctx context.Context, cookies string) (account, checked string) {
	lines := xCookieLines(cookies)
	ct0 := xCookie(lines, "ct0")
	if ct0 == "" || xCookie(lines, "auth_token") == "" {
		return "", RedditSignedOut
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.x.com/1.1/account/settings.json", nil)
	if err != nil {
		return "", RedditUnknown
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Authorization", "Bearer "+xWebBearer)
	req.Header.Set("X-Csrf-Token", ct0)
	req.Header.Set("X-Twitter-Auth-Type", "OAuth2Session")
	req.Header.Set("X-Twitter-Active-User", "yes")
	req.Header.Set("Cookie", cookieHeader(lines))
	resp, err := directClient().Do(req)
	if err != nil {
		return "", RedditUnknown
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return "", RedditSignedOut
	}
	if resp.StatusCode != http.StatusOK {
		return "", RedditUnknown
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var me struct {
		ScreenName string `json:"screen_name"`
	}
	if json.Unmarshal(body, &me) != nil || me.ScreenName == "" {
		return "", RedditUnknown
	}
	return me.ScreenName, RedditOK
}
