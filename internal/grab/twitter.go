package grab

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

// X (Twitter) hides the media of age-restricted posts from the guest access
// yt-dlp uses, and answers "no video could be found". The same posts are
// readable through fxtwitter's public API, which hands out the original
// media URLs on X's own CDN, so it is the fallback when yt-dlp comes up empty.

// errXNotFound is the mirror's answer for a post it cannot see: deleted,
// protected, suspended, or marked sensitive.
var errXNotFound = errors.New("the post is deleted, private or its account is suspended")

var reTweetID = regexp.MustCompile(`(?i)/status(?:es)?/(\d{5,25})`)

// isTwitter reports whether the link is a post on X or one of its mirrors.
func isTwitter(link string) bool {
	h := hostOf(link)
	h = strings.TrimPrefix(strings.ToLower(h), "www.")
	switch h {
	case "x.com", "twitter.com", "mobile.twitter.com", "fxtwitter.com", "vxtwitter.com", "fixupx.com", "fixvx.com":
		return true
	}
	return false
}

type fxMedia struct {
	URL     string `json:"url"`
	Type    string `json:"type"`
	Formats []struct {
		URL       string `json:"url"`
		Container string `json:"container"`
		Bitrate   int    `json:"bitrate"`
	} `json:"formats"`
	Variants []struct {
		URL         string `json:"url"`
		ContentType string `json:"content_type"`
		Bitrate     int    `json:"bitrate"`
	} `json:"variants"`
}

type fxResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Tweet   struct {
		Text   string `json:"text"`
		Author struct {
			ScreenName string `json:"screen_name"`
		} `json:"author"`
		Media struct {
			All []fxMedia `json:"all"`
		} `json:"media"`
	} `json:"tweet"`
}

// bestURL picks the highest quality progressive file of one media item.
func (m fxMedia) bestURL() string {
	best, rate := "", -1
	for _, f := range m.Formats {
		if f.Container == "mp4" && f.Bitrate > rate && f.URL != "" {
			best, rate = f.URL, f.Bitrate
		}
	}
	for _, v := range m.Variants {
		if v.ContentType == "video/mp4" && v.Bitrate > rate && v.URL != "" {
			best, rate = v.URL, v.Bitrate
		}
	}
	if best != "" {
		return best
	}
	if m.Type == "photo" && m.URL != "" {
		// The original-size picture rather than the timeline's reduced one.
		if u, err := url.Parse(m.URL); err == nil && strings.HasSuffix(u.Hostname(), "twimg.com") {
			q := u.Query()
			q.Set("name", "orig")
			u.RawQuery = q.Encode()
			return u.String()
		}
	}
	return m.URL
}

// fetchTwitter downloads every photo, video and GIF of a post through the
// public mirror API. Every request goes through the same public-only dialer.
func (s *Service) fetchTwitter(ctx context.Context, c *http.Client, link, dl string, progress func(float32)) ([]raw, error) {
	m := reTweetID.FindStringSubmatch(link)
	if m == nil {
		return nil, errUnsupported
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.fxtwitter.com/status/"+m[1], nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", browserUA)
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var r fxResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return nil, errUnsupported
	}
	if resp.StatusCode == http.StatusNotFound || r.Code == 404 {
		return nil, errXNotFound
	}
	meta := Meta{Platform: "X", Title: firstLine(r.Tweet.Text), Uploader: r.Tweet.Author.ScreenName}
	var out []raw
	items := r.Tweet.Media.All
	if len(items) > maxItemsPerLink {
		items = items[:maxItemsPerLink]
	}
	for i, it := range items {
		u := it.bestURL()
		if u == "" {
			continue
		}
		p, err := fetchDirect(ctx, c, u, dl, nil)
		if err != nil {
			if len(out) == 0 && i == len(items)-1 {
				return nil, err
			}
			continue
		}
		out = append(out, raw{path: filepath.Clean(p), meta: meta})
		if progress != nil {
			progress(float32(i+1) / float32(len(items)))
		}
	}
	if len(out) == 0 {
		return nil, errUnsupported
	}
	return out, nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return s
}
