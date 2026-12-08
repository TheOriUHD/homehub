package grab

import (
	"strings"
	"testing"
)

func TestRedditPickMedia(t *testing.T) {
	post := `<html><head><meta property="og:video" content="https://external-preview.redd.it/silent.mp4"></head><body>
<shreddit-post content-href="https://www.redgifs.com/watch/ownclipname" domain="redgifs.com" post-type="video">
<shreddit-embed html="&lt;iframe src=&quot;https://www.redgifs.com/ifr/ownclipname&quot;&gt;"></shreddit-embed>
</shreddit-post>
<aside><shreddit-post content-href="https://www.redgifs.com/watch/otherclip"></shreddit-post></aside></body></html>`
	if got, p := pickMedia(post); got != "https://www.redgifs.com/watch/ownclipname" || p != "RedGIFs" {
		t.Fatalf("redgifs post: %q %q", got, p)
	}

	video := `<shreddit-post post-type="video"><shreddit-player-2 src="https:\/\/v.redd.it\/abc123\/HLSPlaylist.m3u8?a=1&f=sd"></shreddit-player-2></shreddit-post>
<shreddit-post><shreddit-player-2 src="https://v.redd.it/zzz999/HLSPlaylist.m3u8"></shreddit-player-2></shreddit-post>`
	if got, p := pickMedia(video); got != "https://v.redd.it/abc123/HLSPlaylist.m3u8?a=1&f=sd" || p != "Reddit" {
		t.Fatalf("reddit video: %q %q", got, p)
	}

	// No post element: an unambiguous link is used, two different ones are not.
	if got, _ := pickMedia(`<a href="https://redgifs.com/watch/onlyone">x</a>`); got != "https://www.redgifs.com/watch/onlyone" {
		t.Fatalf("single link: %q", got)
	}
	if got, _ := pickMedia(`<a href="https://redgifs.com/watch/one"></a><a href="https://redgifs.com/watch/two"></a>`); got != "" {
		t.Fatalf("ambiguous links used: %q", got)
	}
	if got, _ := pickMedia(`<shreddit-post post-type="image"></shreddit-post>`); got != "" {
		t.Fatalf("image post: %q", got)
	}
}

func TestRedditLinksAndCookies(t *testing.T) {
	for link, want := range map[string]bool{
		"https://www.reddit.com/r/x/comments/abc/t/": true,
		"https://reddit.com/r/x/s/AbCdEf":            true,
		"https://old.reddit.com/r/x/comments/abc/":   true,
		"https://redd.it/abc":                        true,
		"https://v.redd.it/abc":                      true,
		"https://notreddit.com/r/x":                  false,
		"https://www.redgifs.com/watch/x":            false,
	} {
		if isReddit(link) != want {
			t.Errorf("isReddit(%s) = %v", link, !want)
		}
	}
	header := cookieLines("reddit_session=abc; token_v2=xyz;  ")
	if len(header) != 2 || cookieHeader(header) != "reddit_session=abc; token_v2=xyz" {
		t.Fatalf("header form: %q", header)
	}
	txt := "# Netscape HTTP Cookie File\n.reddit.com\tTRUE\t/\tTRUE\t1900000000\treddit_session\tabc\r\n.example.com\tTRUE\t/\tFALSE\t0\tother\tx\n"
	lines := cookieLines(txt)
	if len(lines) != 1 || cookieHeader(lines) != "reddit_session=abc" {
		t.Fatalf("cookies.txt form: %q", lines)
	}
	if !reRedditBlocked.MatchString("ERROR: [reddit] abc: Account authentication is required. Use --cookies") {
		t.Fatal("blocked API not recognised")
	}
	if reRedditBlocked.MatchString("ERROR: [reddit] abc: Private subreddit; an account that has been approved is required") {
		t.Fatal("a really private subreddit taken for the block")
	}
	if !strings.Contains(ytdlpArgs("http://p", "https://x", "--cookies", "c.txt")[len(ytdlpArgs("http://p", "https://x", "--cookies", "c.txt"))-3], "c.txt") {
		t.Fatal("extra args not placed before the URL")
	}
}

func TestRedditLoginCheck(t *testing.T) {
	if a, c := parseRedditMe([]byte(`{"kind":"t2","data":{"name":"burner"}}`)); a != "burner" || c != RedditOK {
		t.Fatalf("signed in: %q %q", a, c)
	}
	if _, c := parseRedditMe([]byte(`{}`)); c != RedditSignedOut {
		t.Fatalf("logged out: %q", c)
	}
	if _, c := parseRedditMe([]byte(`<html>blocked</html>`)); c != RedditUnknown {
		t.Fatalf("block page: %q", c)
	}
	if _, err := NormalizeRedditCookies("hello world"); err == nil {
		t.Fatal("text without cookies accepted")
	}
	got, err := NormalizeRedditCookies("reddit_session=abc; token_v2=x")
	if err != nil || !strings.Contains(got, "\treddit_session\tabc") {
		t.Fatalf("header: %q %v", got, err)
	}
}

func TestRedditPostJSON(t *testing.T) {
	gallery := `[{"data":{"children":[{"data":{
		"gallery_data":{"items":[{"media_id":"b"},{"media_id":"a"},{"media_id":"c"},{"media_id":"gone"}]},
		"media_metadata":{
			"a":{"status":"valid","e":"Image","s":{"u":"https://i.redd.it/a.jpg"}},
			"b":{"status":"valid","e":"AnimatedImage","s":{"gif":"https://i.redd.it/b.gif","mp4":"https://preview.redd.it/b.mp4"}},
			"c":{"status":"valid","e":"RedditVideo","hlsUrl":"https://v.redd.it/c/HLSPlaylist.m3u8"},
			"gone":{"status":"failed"}}}}]}},{"data":{"children":[]}}]`
	p, err := parsePostJSON([]byte(gallery))
	if err != nil {
		t.Fatal(err)
	}
	items, fb := postMedia(p)
	want := []redditMedia{{url: "https://preview.redd.it/b.mp4"}, {url: "https://i.redd.it/a.jpg"}, {url: "https://v.redd.it/c/HLSPlaylist.m3u8", stream: true}}
	if len(items) != 3 || len(fb) != 0 {
		t.Fatalf("gallery: %+v %+v", items, fb)
	}
	for i := range want {
		if items[i] != want[i] {
			t.Fatalf("gallery item %d: %+v", i, items[i])
		}
	}

	rg := `[{"data":{"children":[{"data":{"url_overridden_by_dest":"https://www.redgifs.com/watch/somegif",
		"preview":{"reddit_video_preview":{"hls_url":"https://v.redd.it/x/HLSPlaylist.m3u8"}}}}]}}]`
	p, _ = parsePostJSON([]byte(rg))
	items, fb = postMedia(p)
	if len(items) != 1 || !items[0].stream || len(fb) != 1 || fb[0].url != "https://v.redd.it/x/HLSPlaylist.m3u8" {
		t.Fatalf("redgifs: %+v %+v", items, fb)
	}

	xp := `[{"data":{"children":[{"data":{"url":"https://www.reddit.com/r/a/comments/1/x/",
		"crosspost_parent_list":[{"secure_media":{"reddit_video":{"hls_url":"https://v.redd.it/y/HLSPlaylist.m3u8"}}}]}}]}}]`
	p, _ = parsePostJSON([]byte(xp))
	if items, _ = postMedia(p); len(items) != 1 || items[0].url != "https://v.redd.it/y/HLSPlaylist.m3u8" {
		t.Fatalf("crosspost: %+v", items)
	}

	if got := postJSONURL("https://www.reddit.com/r/a/comments/abc/title/?share_id=x"); got != "https://www.reddit.com/r/a/comments/abc/title.json?raw_json=1" {
		t.Fatalf("json url: %q", got)
	}
	if postJSONURL("https://www.reddit.com/r/a/s/xyz") != "" {
		t.Fatal("share link taken as a post")
	}
	if !reGone.MatchString("[RedGifs] x: Unable to download JSON metadata: HTTP Error 410: Gone") {
		t.Fatal("410 not recognised")
	}
}

func TestProgressFraction(t *testing.T) {
	m := reProgress.FindStringSubmatch("[HH] 50/NA/NA/3/12")
	if f, ok := itemFraction(m); !ok || f != 0.25 {
		t.Fatalf("fragments: %v %v", f, ok)
	}
	m = reProgress.FindStringSubmatch("[HH] 50/NA/200.5/NA/NA")
	if f, ok := itemFraction(m); !ok || f < 0.24 || f > 0.26 {
		t.Fatalf("estimate: %v %v", f, ok)
	}
}
