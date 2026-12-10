package grab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Reddit refuses its JSON API to anonymous clients from many addresses
// (it answers with an HTML block page), and yt-dlp's Reddit extractor
// depends on that API. The post's ordinary web page is still served, so the
// resolver reads it the way a logged-out browser does and takes the media
// the post itself carries: a RedGifs link (downloaded from RedGifs, with
// sound) or Reddit's own video stream (HLS, with audio). Only the post's own
// element is searched, never the recommendations around it. When the page
// yields nothing, yt-dlp gets the post's canonical address, signed in with
// the owner's saved cookies when there are any.

// RedditCookiesFunc returns the saved Reddit cookies (cookies.txt or a
// "name=value; name=value" header), or "" when none are saved.
type RedditCookiesFunc func(ctx context.Context) string

// errRedditBlocked says Reddit refused the API to this server.
var errRedditBlocked = errors.New("reddit blocked the api")

var (
	reRedgifs       = regexp.MustCompile(`(?i)https?:(?:\\?/){2}(?:www\.|v3\.)?redgifs\.com(?:\\?/)(?:watch|ifr)(?:\\?/)([a-z0-9]+)`)
	reRedgifsI      = regexp.MustCompile(`(?i)https?:(?:\\?/){2}i\.redgifs\.com(?:\\?/)i(?:\\?/)([a-z0-9]+)`)
	reRedditHLS     = regexp.MustCompile(`https?:(?:\\?/){2}v\.redd\.it(?:\\?/)[A-Za-z0-9]+(?:\\?/)HLSPlaylist\.m3u8[^"'\s<>\\]*`)
	reRedditDASH    = regexp.MustCompile(`https?:(?:\\?/){2}v\.redd\.it(?:\\?/)[A-Za-z0-9]+(?:\\?/)DASHPlaylist\.mpd[^"'\s<>\\]*`)
	reRedditBlocked = regexp.MustCompile(`(?i)\[reddit\].*(account authentication is required|unable to access the reddit api)`)
)

// isReddit reports whether the link is a Reddit post, share link or video.
func isReddit(link string) bool {
	h := strings.ToLower(hostOf(link))
	if i := strings.IndexByte(h, ':'); i >= 0 {
		h = h[:i]
	}
	return h == "redd.it" || h == "v.redd.it" || h == "reddit.com" || strings.HasSuffix(h, ".reddit.com")
}

// redditPost is what the post page gave away.
type redditPost struct {
	canonical string // the post's address after redirects (share links resolve here)
	media     string // a RedGifs watch URL or a v.redd.it stream, "" when none
	platform  string
}

// postRegion cuts the post's own element out of a new-Reddit page, so links
// in recommended posts are never taken for this one. Pages without it (other
// layouts) yield "" and only an unambiguous match is used.
func postRegion(page string) string {
	i := strings.Index(page, "<shreddit-post")
	if i < 0 {
		return ""
	}
	j := strings.Index(page[i:], "</shreddit-post>")
	if j < 0 {
		return page[i:]
	}
	return page[i : i+j]
}

func unescapeURL(s string) string {
	s = strings.ReplaceAll(s, `\/`, `/`)
	s = strings.ReplaceAll(s, `&`, `&`)
	return html.UnescapeString(s)
}

// pickMedia finds the post's media in its page.
func pickMedia(page string) (string, string) {
	region := postRegion(page)
	scopes := []string{region}
	if region == "" {
		scopes = []string{page}
	}
	for _, scope := range scopes {
		ids := map[string]bool{}
		first := ""
		for _, re := range []*regexp.Regexp{reRedgifs, reRedgifsI} {
			for _, m := range re.FindAllStringSubmatch(scope, -1) {
				id := strings.ToLower(m[1])
				if first == "" {
					first = id
				}
				ids[id] = true
			}
		}
		// Inside the post element the first link is the post's; on a page
		// without one, only a single distinct id is trusted.
		if first != "" && (region != "" || len(ids) == 1) {
			return "https://www.redgifs.com/watch/" + first, "RedGIFs"
		}
		for _, re := range []*regexp.Regexp{reRedditHLS, reRedditDASH} {
			all := re.FindAllString(scope, -1)
			distinct := map[string]bool{}
			for _, m := range all {
				distinct[strings.SplitN(unescapeURL(m), "?", 2)[0]] = true
			}
			if len(all) > 0 && (region != "" || len(distinct) == 1) {
				return unescapeURL(all[0]), "Reddit"
			}
		}
	}
	return "", ""
}

// resolveReddit loads the post page (following share-link redirects) and
// picks out its media.
func resolveReddit(ctx context.Context, c *http.Client, link, cookieHeader string) (redditPost, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return redditPost{}, err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "en")
	if cookieHeader != "" {
		req.Header.Set("Cookie", cookieHeader)
	}
	resp, err := c.Do(req)
	if err != nil {
		return redditPost{}, err
	}
	defer resp.Body.Close()
	post := redditPost{canonical: resp.Request.URL.String()}
	if resp.StatusCode != http.StatusOK {
		return post, nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	post.media, post.platform = pickMedia(string(body))
	return post, nil
}

// cookieLines parses saved cookies, either a cookies.txt export or a
// "name=value; name=value" header, into Netscape lines for Reddit's domain.
func cookieLines(saved string) []string {
	return cookieLinesFor(saved, []string{"reddit.com"}, ".reddit.com")
}

// cookieLinesFor reads a cookies.txt export (keeping only lines for one of
// domains) or a "name=value; …" Cookie header (stamped with defaultDomain)
// into cookies.txt lines.
func cookieLinesFor(saved string, domains []string, defaultDomain string) []string {
	saved = strings.TrimSpace(saved)
	if saved == "" {
		return nil
	}
	var out []string
	if strings.Contains(saved, "\t") {
		for _, l := range strings.Split(saved, "\n") {
			l = strings.TrimRight(l, "\r")
			f := strings.Split(l, "\t")
			if len(f) != 7 {
				continue
			}
			for _, d := range domains {
				if strings.Contains(strings.ToLower(f[0]), d) {
					out = append(out, l)
					break
				}
			}
		}
		return out
	}
	for _, part := range strings.Split(saved, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || name == "" {
			continue
		}
		out = append(out, strings.Join([]string{defaultDomain, "TRUE", "/", "TRUE", "0", name, value}, "\t"))
	}
	return out
}

// cookieHeader turns the parsed lines into a Cookie request header.
func cookieHeader(lines []string) string {
	var parts []string
	for _, l := range lines {
		f := strings.Split(l, "\t")
		parts = append(parts, f[5]+"="+f[6])
	}
	return strings.Join(parts, "; ")
}

// writeCookieFile puts the cookies where only the engine's user can read
// them, for yt-dlp's --cookies; the work directory is removed afterwards.
func (s *Service) writeCookieFile(dir string, lines []string) (string, error) {
	p := filepath.Join(dir, "site-cookies.txt")
	data := "# Netscape HTTP Cookie File\n" + strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		return "", err
	}
	if err := s.runner.Handover(p); err != nil {
		_ = os.Remove(p)
		return "", err
	}
	return p, nil
}

// ---- the post's JSON (with the saved login) -------------------------------------

// redditMedia is one thing to download from a post.
type redditMedia struct {
	url    string
	stream bool // yt-dlp (a stream or a RedGifs page); otherwise a plain file
}

type rVideo struct {
	HLS      string `json:"hls_url"`
	Fallback string `json:"fallback_url"`
}

type rPost struct {
	Dest        string `json:"url_overridden_by_dest"`
	URL         string `json:"url"`
	PostHint    string `json:"post_hint"`
	GalleryData *struct {
		Items []struct {
			MediaID string `json:"media_id"`
		} `json:"items"`
	} `json:"gallery_data"`
	MediaMetadata map[string]struct {
		Status string `json:"status"`
		E      string `json:"e"`
		S      struct {
			U   string `json:"u"`
			Gif string `json:"gif"`
			MP4 string `json:"mp4"`
		} `json:"s"`
		HLS string `json:"hlsUrl"`
	} `json:"media_metadata"`
	SecureMedia *struct {
		RedditVideo *rVideo `json:"reddit_video"`
	} `json:"secure_media"`
	Media *struct {
		RedditVideo *rVideo `json:"reddit_video"`
	} `json:"media"`
	Preview *struct {
		RVP *rVideo `json:"reddit_video_preview"`
	} `json:"preview"`
	Crosspost []rPost `json:"crosspost_parent_list"`
}

// postJSONURL turns a post address into its JSON listing.
func postJSONURL(canonical string) string {
	u, err := url.Parse(canonical)
	if err != nil || !strings.Contains(u.Path, "/comments/") {
		return ""
	}
	return "https://www.reddit.com" + strings.TrimRight(u.Path, "/") + ".json?raw_json=1"
}

func videoURL(v *rVideo) string {
	if v == nil {
		return ""
	}
	if v.HLS != "" {
		return v.HLS
	}
	return v.Fallback
}

// postMedia lists the post's media in order. fallback is Reddit's own
// soundless copy of an external clip, used only when the clip itself is gone.
func postMedia(p rPost) (items, fallback []redditMedia) {
	if p.GalleryData != nil && len(p.GalleryData.Items) > 0 {
		for _, it := range p.GalleryData.Items {
			m, ok := p.MediaMetadata[it.MediaID]
			if !ok || (m.Status != "" && m.Status != "valid") {
				continue
			}
			switch {
			case m.E == "RedditVideo" && m.HLS != "":
				items = append(items, redditMedia{url: m.HLS, stream: true})
			case m.S.MP4 != "":
				items = append(items, redditMedia{url: m.S.MP4})
			case m.S.U != "":
				items = append(items, redditMedia{url: m.S.U})
			case m.S.Gif != "":
				items = append(items, redditMedia{url: m.S.Gif})
			}
			if len(items) >= maxItemsPerLink {
				break
			}
		}
		return items, nil
	}
	for _, v := range []*rVideo{videoOf(p.SecureMedia), videoOf(p.Media)} {
		if u := videoURL(v); u != "" {
			return []redditMedia{{url: u, stream: true}}, nil
		}
	}
	dest := firstNonEmpty(p.Dest, p.URL)
	var preview []redditMedia
	if p.Preview != nil {
		if u := videoURL(p.Preview.RVP); u != "" {
			preview = []redditMedia{{url: u, stream: true}}
		}
	}
	switch {
	case reRedgifs.MatchString(dest) || reRedgifsI.MatchString(dest):
		return []redditMedia{{url: dest, stream: true}}, preview
	case p.PostHint == "image" || strings.HasPrefix(dest, "https://i.redd.it/"):
		return []redditMedia{{url: dest}}, nil
	case len(preview) > 0:
		return preview, nil
	}
	if len(p.Crosspost) > 0 {
		return postMedia(p.Crosspost[0])
	}
	return nil, nil
}

func videoOf(m *struct {
	RedditVideo *rVideo `json:"reddit_video"`
}) *rVideo {
	if m == nil {
		return nil
	}
	return m.RedditVideo
}

// parsePostJSON reads the post out of Reddit's [post listing, comments] reply.
func parsePostJSON(body []byte) (rPost, error) {
	var listings []struct {
		Data struct {
			Children []struct {
				Data rPost `json:"data"`
			} `json:"children"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &listings); err != nil {
		return rPost{}, err
	}
	if len(listings) == 0 || len(listings[0].Data.Children) == 0 {
		return rPost{}, errors.New("no post in the reply")
	}
	return listings[0].Data.Children[0].Data, nil
}

// fetchPostJSON asks Reddit for the post as the saved login.
func fetchPostJSON(ctx context.Context, c *http.Client, canonical, cookieHeader string) (rPost, error) {
	target := postJSONURL(canonical)
	if target == "" {
		return rPost{}, errors.New("not a post address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return rPost{}, err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept", "application/json")
	if cookieHeader != "" {
		req.Header.Set("Cookie", cookieHeader)
	}
	resp, err := c.Do(req)
	if err != nil {
		return rPost{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return rPost{}, fmt.Errorf("reddit answered HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return rPost{}, err
	}
	return parsePostJSON(body)
}
