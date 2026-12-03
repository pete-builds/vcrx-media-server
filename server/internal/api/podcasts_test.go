package api

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pete-builds/vcrx-media-server/server/internal/podcasts"
)

// podcastAudio is an episode's bytes as its host serves them.
var podcastAudio = func() []byte {
	b := make([]byte, 4000)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}()

// podcastHost is a podcast host on loopback: two synthetic feeds, one marked
// explicit, their artwork and audio, and a stand-in for Apple's search. The
// service under test reaches it only because its address is in AllowHosts.
type podcastHost struct {
	srv                     *httptest.Server
	explicitURL, cleanURL   string
	podcast, episode        int64 // the explicit show and its episode, once the walk subscribes
	explicitTitle, epTitle  string
	cleanTitle, cleanEpName string
	// genresAsked are the genre ids Apple's chart was asked for.
	mu          sync.Mutex
	genresAsked []string
}

func (h *podcastHost) asked() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.genresAsked...)
}

func podcastFeed(base, title, explicit, episode, audio string) string {
	return fmt.Sprintf(`<?xml version="1.0"?>
<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"><channel>
<title>%s</title><itunes:author>Walk Host</itunes:author><description>A show for the walk.</description>
<itunes:explicit>%s</itunes:explicit><itunes:image href="%s/art.png"/>
<item><title>%s</title><guid>%s-1</guid><pubDate>%s</pubDate><itunes:duration>600</itunes:duration>
<itunes:image href="%s/ep.png"/><enclosure url="%s/%s" type="audio/mpeg" length="4000"/></item>
</channel></rss>`, title, explicit, base, episode, audio, time.Now().Add(-time.Hour).Format(time.RFC1123Z), base, base, audio)
}

func withPodcasts(t *testing.T, f *fixture) *podcastHost {
	t.Helper()
	h := &podcastHost{explicitTitle: "Walk After Dark", epTitle: "Night Shift", cleanTitle: "Walk Mornings", cleanEpName: "Sunrise"}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		switch r.URL.Path {
		case "/after-dark.xml":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = io.WriteString(w, podcastFeed(base, h.explicitTitle, "yes", h.epTitle, "night.mp3"))
		case "/mornings.xml":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = io.WriteString(w, podcastFeed(base, h.cleanTitle, "no", h.cleanEpName, "page.mp3"))
		case "/art.png", "/ep.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = io.WriteString(w, "\x89PNG\r\n\x1a\n"+r.URL.Path)
		case "/night.mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			http.ServeContent(w, r, "night.mp3", time.Unix(0, 0), bytes.NewReader(podcastAudio))
		case "/page.mp3":
			// A host that answers with a page instead of audio.
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<script>alert(1)</script>")
		case "/lookup":
			_, _ = fmt.Fprintf(w, `{"results":[
				{"collectionId":501,"collectionName":%q,"artistName":"Walk Host","feedUrl":"%s/after-dark.xml","collectionExplicitness":"explicit"},
				{"collectionId":502,"collectionName":%q,"artistName":"Walk Host","feedUrl":"%s/mornings.xml","collectionExplicitness":"notExplicit"}]}`,
				h.explicitTitle, base, h.cleanTitle, base)
		case "/search":
			_, _ = fmt.Fprintf(w, `{"results":[
				{"collectionName":%q,"artistName":"Walk Host","feedUrl":"%s/after-dark.xml","collectionExplicitness":"explicit"},
				{"collectionName":%q,"artistName":"Walk Host","feedUrl":"%s/mornings.xml","collectionExplicitness":"notExplicit"}]}`,
				h.explicitTitle, base, h.cleanTitle, base)
		default:
			// Apple's chart: /rss/toppodcasts/limit=n/genre=id/json.
			if rest, ok := strings.CutPrefix(r.URL.Path, "/rss/toppodcasts/"); ok {
				h.mu.Lock()
				h.genresAsked = append(h.genresAsked, rest)
				h.mu.Unlock()
				_, _ = io.WriteString(w, `{"feed":{"entry":[{"id":{"attributes":{"im:id":"501"}}},{"id":{"attributes":{"im:id":"502"}}}]}}`)
				return
			}
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(h.srv.Close)
	h.explicitURL, h.cleanURL = h.srv.URL+"/after-dark.xml", h.srv.URL+"/mornings.xml"
	svc := podcasts.NewService(&podcasts.Store{DB: f.db}, podcasts.Guard{AllowHosts: []string{strings.TrimPrefix(h.srv.URL, "http://")}}, t.TempDir())
	svc.Search, svc.SearchURL = true, h.srv.URL+"/search"
	svc.ChartURL, svc.LookupURL = h.srv.URL+"/rss/toppodcasts", h.srv.URL+"/lookup"
	svc.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	f.srv.Podcasts = &Podcasts{Service: svc}
	return h
}

// subscribe subscribes tok to feed and returns the show's id and its newest
// episode's.
func (h *podcastHost) subscribe(t *testing.T, f *fixture, tok, feed string) (int64, int64) {
	t.Helper()
	r := f.do("POST", "/api/v1/podcasts", tok, map[string]any{"url": feed})
	var out struct{ Podcast struct{ ID int64 } }
	r.json(t, &out)
	if (r.code != 201 && r.code != 200) || out.Podcast.ID == 0 {
		t.Fatalf("subscribe to %s: %d %s", feed, r.code, r.body)
	}
	r = f.do("GET", fmt.Sprintf("/api/v1/podcasts/shows/%d", out.Podcast.ID), tok, nil)
	var show struct{ Episodes []struct{ ID int64 } }
	r.json(t, &show)
	if r.code != 200 || len(show.Episodes) == 0 {
		t.Fatalf("show %d: %d %s", out.Podcast.ID, r.code, r.body)
	}
	return out.Podcast.ID, show.Episodes[0].ID
}

// The stream route is a proxy: a Range goes to the host and its partial
// answer comes back as it is, a full GET is the whole file (the phone app's
// download), HEAD has no body, and a host answering with anything but audio
// is passed on as bytes a browser will not run.
func TestPodcastStreamPassesRangeOn(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := withPodcasts(t, f)
	_, ep := h.subscribe(t, f, f.friendTok, h.explicitURL)
	path := fmt.Sprintf("/api/v1/podcasts/episodes/%d/stream", ep)

	r := f.do("GET", path, f.friendTok, nil, "Range", "bytes=100-199")
	if r.code != http.StatusPartialContent || r.hdr.Get("Content-Range") != "bytes 100-199/4000" || !bytes.Equal(r.body, podcastAudio[100:200]) {
		t.Fatalf("range: %d %q %d bytes", r.code, r.hdr.Get("Content-Range"), len(r.body))
	}
	if r.hdr.Get("Content-Type") != "audio/mpeg" || r.hdr.Get("Content-Length") != "100" {
		t.Fatalf("range headers: %v", r.hdr)
	}
	r = f.do("GET", path, f.friendTok, nil)
	if r.code != 200 || !bytes.Equal(r.body, podcastAudio) || r.hdr.Get("Accept-Ranges") != "bytes" || r.hdr.Get("Content-Length") != "4000" {
		t.Fatalf("download: %d %d bytes %v", r.code, len(r.body), r.hdr)
	}
	r = f.do("HEAD", path, f.friendTok, nil)
	if r.code != 200 || len(r.body) != 0 || r.hdr.Get("Content-Length") != "4000" {
		t.Fatalf("head: %d %d bytes %v", r.code, len(r.body), r.hdr)
	}
	r = f.do("GET", path, f.friendTok, nil, "Range", "bytes=9000-")
	if r.code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("range past the end: %d", r.code)
	}

	_, page := h.subscribe(t, f, f.friendTok, h.cleanURL)
	r = f.do("GET", fmt.Sprintf("/api/v1/podcasts/episodes/%d/stream", page), f.friendTok, nil)
	// The feed says audio/mpeg; the host's text/html is not passed on.
	if r.code != 200 || r.hdr.Get("Content-Type") != "audio/mpeg" || r.hdr.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(r.hdr.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("page as audio: %d %v", r.code, r.hdr)
	}
}

// Progress, played and new are the caller's own; a place near the end marks
// the episode played.
func TestPodcastProgressIsTheCallersOwn(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := withPodcasts(t, f)
	show, ep := h.subscribe(t, f, f.friendTok, h.cleanURL)
	h.subscribe(t, f, f.adminTok, h.cleanURL)
	prog := fmt.Sprintf("/api/v1/podcasts/episodes/%d/progress", ep)

	if r := f.do("PUT", prog, f.friendTok, map[string]any{"position_seconds": 125.5}); r.code != 200 {
		t.Fatalf("save: %d %s", r.code, r.body)
	}
	var p struct {
		Position float64 `json:"position_seconds"`
		Played   bool
		Duration *int64 `json:"duration_seconds"`
	}
	f.do("GET", prog, f.friendTok, nil).json(t, &p)
	if p.Position != 125.5 || p.Played || p.Duration == nil || *p.Duration != 600 {
		t.Fatalf("friend's place: %+v", p)
	}
	p.Position = -1
	f.do("GET", prog, f.adminTok, nil).json(t, &p)
	if p.Position != 0 {
		t.Fatalf("the admin sees the friend's place: %+v", p)
	}
	// Started, so no longer new for the friend; still new for the admin.
	var news struct{ Episodes []struct{ ID int64 } }
	f.do("GET", "/api/v1/podcasts/new", f.friendTok, nil).json(t, &news)
	if len(news.Episodes) != 0 {
		t.Fatalf("a started episode is new: %+v", news)
	}
	f.do("GET", "/api/v1/podcasts/new", f.adminTok, nil).json(t, &news)
	if len(news.Episodes) != 1 || news.Episodes[0].ID != ep {
		t.Fatalf("admin's new: %+v", news)
	}
	if r := f.do("PUT", prog, f.friendTok, map[string]any{"position_seconds": 590}); r.code != 200 || !strings.Contains(string(r.body), `"played":true`) {
		t.Fatalf("near the end: %d %s", r.code, r.body)
	}
	var list struct {
		Podcasts []struct{ ID, UnplayedCount int64 }
	}
	f.do("GET", "/api/v1/podcasts", f.friendTok, nil).json(t, &list)
	if len(list.Podcasts) != 1 || list.Podcasts[0].ID != show || list.Podcasts[0].UnplayedCount != 0 {
		t.Fatalf("unplayed after playing: %+v", list)
	}
	played := fmt.Sprintf("/api/v1/podcasts/episodes/%d/played", ep)
	if r := f.do("PUT", played, f.friendTok, map[string]any{"played": false}); r.code != 200 || !strings.Contains(string(r.body), `"played":false`) {
		t.Fatalf("unplayed: %d %s", r.code, r.body)
	}
	for _, bad := range []map[string]any{{}, {"position_seconds": -3}, {"position_seconds": "x"}} {
		if r := f.do("PUT", prog, f.friendTok, bad); r.code != 400 {
			t.Errorf("bad progress %v: %d", bad, r.code)
		}
	}
	if r := f.do("PUT", played, f.friendTok, map[string]any{}); r.code != 400 {
		t.Errorf("played without a value: %d", r.code)
	}
	// Unsubscribed, the episode is gone for the friend, not for the admin.
	if r := f.do("DELETE", fmt.Sprintf("/api/v1/podcasts/shows/%d", show), f.friendTok, nil); r.code != 204 {
		t.Fatalf("unsubscribe: %d %s", r.code, r.body)
	}
	if r := f.do("GET", prog, f.friendTok, nil); r.code != 404 {
		t.Fatalf("after unsubscribing: %d", r.code)
	}
	if r := f.do("GET", prog, f.adminTok, nil); r.code != 200 {
		t.Fatalf("the admin's subscription: %d", r.code)
	}
}

// Podcasts are for accounts and household profiles. An invited device or a
// linked server is refused every route, and /me tells each caller whether it
// has podcasts. Off, every route is a 404.
func TestPodcastsAreForAccountsOnly(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	me := func(tok string) (bool, bool) {
		var out struct {
			Podcasts      bool `json:"podcasts"`
			PodcastSearch bool `json:"podcast_search"`
		}
		r := f.do("GET", "/api/v1/me", tok, nil)
		r.json(t, &out)
		return out.Podcasts, out.PodcastSearch
	}
	if on, _ := me(f.friendTok); on {
		t.Fatal("podcasts offered while off")
	}
	if r := f.do("GET", "/api/v1/podcasts", f.friendTok, nil); r.code != 404 || !strings.Contains(string(r.body), "podcasts_off") {
		t.Fatalf("off: %d %s", r.code, r.body)
	}
	withPodcasts(t, f)
	if on, search := me(f.friendTok); !on || !search {
		t.Fatalf("account: podcasts %v search %v", on, search)
	}
	device := f.invite(map[string]any{"name": "Den TV"})
	peer := f.linkServer(map[string]any{"name": "A friend's server"})
	for _, tok := range []string{device.token, peer.token} {
		if on, _ := me(tok); on {
			t.Error("podcasts offered to an invited device or linked server")
		}
		for _, rt := range f.srv.podcastRoutes() {
			path := routeParam.ReplaceAllString(rt.Path, "1")
			if r := f.do(rt.Method, path, tok, nil); r.code != http.StatusForbidden || (rt.Method != "HEAD" && !strings.Contains(string(r.body), "accounts_only")) {
				t.Errorf("%s %s: %d %.120s, want 403 accounts_only", rt.Method, rt.Path, r.code, r.body)
			}
		}
	}
}

// A feed URL is the user's, so the server refuses to fetch anything that is
// not a public address: by the URL itself, and when a host it may fetch
// redirects somewhere it may not.
func TestPodcastSubscribeRefusesPrivateAddresses(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := withPodcasts(t, f)
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the server fetched %s from a private address", r.URL)
	}))
	defer inside.Close()
	bounce := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, inside.URL+"/feed.xml", http.StatusFound)
	}))
	defer bounce.Close()
	g := f.srv.Podcasts.Service.Guard
	g.AllowHosts = append(g.AllowHosts, strings.TrimPrefix(bounce.URL, "http://"))
	svc := podcasts.NewService(f.srv.Podcasts.Service.Store, g, t.TempDir())
	f.srv.Podcasts.Service = svc

	for _, u := range []string{inside.URL + "/feed.xml", "http://localhost/feed.xml", "http://10.9.9.9/feed.xml", "http://[::1]/feed.xml",
		"http://169.254.169.254/latest/meta-data/", "file:///etc/passwd", "gopher://feeds.example.com/x"} {
		if r := f.do("POST", "/api/v1/podcasts", f.friendTok, map[string]any{"url": u}); r.code != 400 || !strings.Contains(string(r.body), "bad_url") {
			t.Errorf("%s: %d %s", u, r.code, r.body)
		}
	}
	r := f.do("POST", "/api/v1/podcasts", f.friendTok, map[string]any{"url": bounce.URL + "/feed.xml"})
	if r.code != 422 || !strings.Contains(string(r.body), "public internet") {
		t.Errorf("redirect to loopback: %d %s", r.code, r.body)
	}
	_ = h
}

// A kids profile (a content rating ceiling under R) never sees a show marked
// explicit: not in its list, search, OPML import or a subscription by URL.
func TestPodcastsHideExplicitFromAKidsProfile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := withPodcasts(t, f)
	h.subscribe(t, f, f.friendTok, h.explicitURL)
	h.subscribe(t, f, f.friendTok, h.cleanURL)
	friend := f.userID("friend")
	if r := f.do("PUT", fmt.Sprintf("/api/v1/admin/users/%d/policy", friend), f.adminTok, map[string]any{"max_content_rating": "PG"}); r.code != 204 {
		t.Fatalf("policy: %d %s", r.code, r.body)
	}
	for _, path := range []string{"/api/v1/podcasts", "/api/v1/podcasts/new", "/api/v1/podcasts/search?q=walk", "/api/v1/podcasts/opml", "/api/v1/podcasts/charts/1303"} {
		r := f.do("GET", path, f.friendTok, nil)
		if r.code != 200 || strings.Contains(string(r.body), h.explicitTitle) || strings.Contains(string(r.body), h.epTitle) {
			t.Errorf("%s: %d %s", path, r.code, r.body)
		}
		if path != "/api/v1/podcasts/new" && !strings.Contains(string(r.body), h.cleanTitle) {
			t.Errorf("%s lost the clean show: %s", path, r.body)
		}
	}
	if r := f.do("POST", "/api/v1/podcasts", f.friendTok, map[string]any{"url": h.explicitURL}); r.code != 403 || !strings.Contains(string(r.body), `"explicit"`) {
		t.Errorf("subscribe to explicit: %d %s", r.code, r.body)
	}
	opml := fmt.Sprintf(`<opml version="2.0"><body><outline type="rss" text="a" xmlUrl="%s"/><outline type="rss" text="b" xmlUrl="%s"/></body></opml>`, h.explicitURL, h.cleanURL)
	r := f.do("POST", "/api/v1/podcasts/opml", f.friendTok, rawBody(opml))
	if r.code != 200 || !strings.Contains(string(r.body), `"already":1`) || !strings.Contains(string(r.body), "Marked explicit") {
		t.Errorf("opml import: %d %s", r.code, r.body)
	}
}

// Categories are each person's own (an account and a household profile on
// the same server keep separate picks), only listed ids are taken, and a
// Popular row marks the caller's own subscriptions. Only the listed genres
// are ever asked of Apple.
func TestPodcastCategoriesAndCharts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := withPodcasts(t, f)
	type cats struct {
		Categories []struct {
			ID   int
			Name string
		}
		Picked []int
		Chosen bool
	}
	get := func(tok string) cats {
		t.Helper()
		var c cats
		r := f.do("GET", "/api/v1/podcasts/categories", tok, nil)
		r.json(t, &c)
		if r.code != 200 {
			t.Fatalf("categories: %d %s", r.code, r.body)
		}
		return c
	}
	c := get(f.friendTok)
	if c.Chosen || c.Picked == nil || len(c.Picked) != 0 || len(c.Categories) != len(podcasts.Genres) || c.Categories[0].Name != "Arts" {
		t.Fatalf("before choosing: %+v", c)
	}
	r := f.do("PUT", "/api/v1/podcasts/categories", f.friendTok, map[string]any{"picked": []int{1488, 1303, 1488}})
	if r.code != 200 || !strings.Contains(string(r.body), `"picked":[1488,1303]`) || !strings.Contains(string(r.body), `"chosen":true`) {
		t.Fatalf("save: %d %s", r.code, r.body)
	}
	if c := get(f.friendTok); !c.Chosen || fmt.Sprint(c.Picked) != "[1488 1303]" {
		t.Fatalf("after saving: %+v", c)
	}
	if c := get(f.adminTok); c.Chosen || len(c.Picked) != 0 {
		t.Fatalf("the admin has the friend's picks: %+v", c)
	}
	for _, bad := range []any{map[string]any{"picked": []int{1303, 4242}}, map[string]any{}, map[string]any{"picked": "1303"},
		map[string]any{"picked": []int{1303}, "extra": 1}, map[string]any{"picked": append(make([]int, 0, 20), 1303, 1303, 1303, 1303, 1303, 1303, 1303, 1303, 1303, 1303,
			1303, 1303, 1303, 1303, 1303, 1303, 1303, 1303, 1303, 1303)}} {
		if r := f.do("PUT", "/api/v1/podcasts/categories", f.friendTok, bad); r.code != 400 {
			t.Errorf("bad picks %v: %d %s", bad, r.code, r.body)
		}
	}
	if c := get(f.friendTok); fmt.Sprint(c.Picked) != "[1488 1303]" {
		t.Fatalf("a refused save changed the picks: %+v", c)
	}
	if r := f.do("PUT", "/api/v1/podcasts/categories", f.adminTok, map[string]any{"picked": []int{}}); r.code != 200 || !strings.Contains(string(r.body), `"picked":[]`) {
		t.Fatalf("choosing none: %d %s", r.code, r.body)
	}
	if c := get(f.adminTok); !c.Chosen || len(c.Picked) != 0 {
		t.Fatalf("after choosing none: %+v", c)
	}

	type chart struct {
		Category struct {
			ID   int
			Name string
		}
		Shows []struct {
			Title      string
			FeedURL    string `json:"feed_url"`
			Explicit   bool
			Subscribed bool
			PodcastID  int64 `json:"podcast_id"`
		}
	}
	var ch chart
	r = f.do("GET", "/api/v1/podcasts/charts/1303", f.friendTok, nil)
	r.json(t, &ch)
	if r.code != 200 || ch.Category.Name != "Comedy" || len(ch.Shows) != 2 || ch.Shows[0].Title != h.explicitTitle || !ch.Shows[0].Explicit ||
		ch.Shows[1].FeedURL != h.cleanURL || ch.Shows[1].Subscribed {
		t.Fatalf("chart: %d %s", r.code, r.body)
	}
	show, _ := h.subscribe(t, f, f.friendTok, h.cleanURL)
	r = f.do("GET", "/api/v1/podcasts/charts/1303", f.friendTok, nil)
	r.json(t, &ch)
	if !ch.Shows[1].Subscribed || ch.Shows[1].PodcastID != show || ch.Shows[0].Subscribed || strings.Contains(string(r.body), `"podcast_id":0`) {
		t.Fatalf("after subscribing: %s", r.body)
	}
	r = f.do("GET", "/api/v1/podcasts/charts/1303", f.adminTok, nil)
	r.json(t, &ch)
	if ch.Shows[1].Subscribed {
		t.Fatalf("the admin sees the friend's subscription: %s", r.body)
	}
	for _, path := range []string{"/api/v1/podcasts/charts/4242", "/api/v1/podcasts/charts/0", "/api/v1/podcasts/charts/x", "/api/v1/podcasts/charts/4294968599"} {
		if r := f.do("GET", path, f.friendTok, nil); r.code != 404 {
			t.Errorf("%s: %d %s", path, r.code, r.body)
		}
	}
	if got := h.asked(); fmt.Sprint(got) != "[limit=30/genre=1303/json]" {
		t.Fatalf("Apple was asked for %q", got)
	}

	// Search off: the categories and charts answer as search does.
	f.srv.Podcasts.Service.Search = false
	offRoutes := []struct{ method, path string }{{"GET", "/api/v1/podcasts/categories"}, {"PUT", "/api/v1/podcasts/categories"},
		{"GET", "/api/v1/podcasts/charts/1303"}, {"GET", "/api/v1/podcasts/charts/x"}}
	for _, rt := range offRoutes {
		if r := f.do(rt.method, rt.path, f.friendTok, map[string]any{"picked": []int{1303}}); r.code != 404 || !strings.Contains(string(r.body), "search_off") {
			t.Errorf("%s %s with search off: %d %s", rt.method, rt.path, r.code, r.body)
		}
	}
	// Podcasts off: every one says so, whatever the id.
	f.srv.Podcasts = nil
	for _, rt := range offRoutes {
		if r := f.do(rt.method, rt.path, f.friendTok, map[string]any{"picked": []int{1303}}); r.code != 404 || !strings.Contains(string(r.body), "podcasts_off") {
			t.Errorf("%s %s with podcasts off: %d %s", rt.method, rt.path, r.code, r.body)
		}
	}
}

// Continue listening is the caller's own episodes part way through: the
// friend's place puts the episode in their row and not the admin's, a
// finished episode leaves it, a silly limit is held to the row's size, and
// unsubscribing takes it away.
func TestPodcastContinue(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := withPodcasts(t, f)
	show, ep := h.subscribe(t, f, f.friendTok, h.cleanURL)
	h.subscribe(t, f, f.adminTok, h.cleanURL)
	type row struct {
		Episodes []struct {
			ID       int64
			Title    string
			Position float64 `json:"position_seconds"`
		}
	}
	get := func(tok, query string) row {
		t.Helper()
		var out row
		r := f.do("GET", "/api/v1/podcasts/continue"+query, tok, nil)
		r.json(t, &out)
		if r.code != 200 || out.Episodes == nil {
			t.Fatalf("continue%s: %d %s", query, r.code, r.body)
		}
		return out
	}
	if got := get(f.friendTok, ""); len(got.Episodes) != 0 {
		t.Fatalf("nothing started yet: %+v", got)
	}
	prog := fmt.Sprintf("/api/v1/podcasts/episodes/%d/progress", ep)
	if r := f.do("PUT", prog, f.friendTok, map[string]any{"position_seconds": 125.5}); r.code != 200 {
		t.Fatalf("save: %d %s", r.code, r.body)
	}
	for _, q := range []string{"", "?limit=1", "?limit=0", "?limit=-4", "?limit=100000", "?limit=x"} {
		got := get(f.friendTok, q)
		if len(got.Episodes) != 1 || got.Episodes[0].ID != ep || got.Episodes[0].Title != h.cleanEpName || got.Episodes[0].Position != 125.5 {
			t.Fatalf("friend's row%s: %+v", q, got)
		}
	}
	if got := get(f.adminTok, ""); len(got.Episodes) != 0 {
		t.Fatalf("the admin sees the friend's place: %+v", got)
	}
	if r := f.do("PUT", prog, f.friendTok, map[string]any{"position_seconds": 590}); r.code != 200 {
		t.Fatalf("near the end: %d %s", r.code, r.body)
	}
	if got := get(f.friendTok, ""); len(got.Episodes) != 0 {
		t.Fatalf("a played episode stays in Continue listening: %+v", got)
	}
	// Marked unplayed and started again.
	if r := f.do("PUT", fmt.Sprintf("/api/v1/podcasts/episodes/%d/played", ep), f.friendTok, map[string]any{"played": false}); r.code != 200 {
		t.Fatalf("unplayed: %d %s", r.code, r.body)
	}
	if r := f.do("PUT", prog, f.friendTok, map[string]any{"position_seconds": 60}); r.code != 200 {
		t.Fatalf("save again: %d %s", r.code, r.body)
	}
	if got := get(f.friendTok, ""); len(got.Episodes) != 1 {
		t.Fatalf("started again: %+v", got)
	}
	if r := f.do("DELETE", fmt.Sprintf("/api/v1/podcasts/shows/%d", show), f.friendTok, nil); r.code != 204 {
		t.Fatalf("unsubscribe: %d %s", r.code, r.body)
	}
	if got := get(f.friendTok, ""); len(got.Episodes) != 0 {
		t.Fatalf("an unsubscribed show's episode: %+v", got)
	}
}

// The row is capped: a person part way through more episodes than it holds
// gets the most recent ones.
func TestPodcastContinueIsCapped(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := withPodcasts(t, f)
	_, ep := h.subscribe(t, f, f.friendTok, h.cleanURL)
	friend := f.userID("friend")
	var podcastID int64
	if err := f.db.QueryRow(`SELECT podcast_id FROM podcast_episodes WHERE id = ?`, ep).Scan(&podcastID); err != nil {
		t.Fatal(err)
	}
	for i := range podcasts.ContinueRow + 5 {
		var id int64
		if err := f.db.QueryRow(`INSERT INTO podcast_episodes (podcast_id, guid, title, enclosure_url, added_at) VALUES (?, ?, ?, 'http://x/a.mp3', 0) RETURNING id`,
			podcastID, fmt.Sprint("extra-", i), fmt.Sprint("Extra ", i)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec(`INSERT INTO podcast_episode_state (user_id, episode_id, position_seconds, played, updated_at) VALUES (?, ?, 10, 0, ?)`, friend, id, 1000+i); err != nil {
			t.Fatal(err)
		}
	}
	var out struct{ Episodes []struct{ Title string } }
	r := f.do("GET", "/api/v1/podcasts/continue?limit=500", f.friendTok, nil)
	r.json(t, &out)
	if r.code != 200 || len(out.Episodes) != podcasts.ContinueRow || out.Episodes[0].Title != fmt.Sprint("Extra ", podcasts.ContinueRow+4) {
		t.Fatalf("capped row: %d %d %+v", r.code, len(out.Episodes), out.Episodes)
	}
}

// Search results mark the caller's own subscriptions, as a Popular row does.
func TestPodcastSearchMarksSubscriptions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := withPodcasts(t, f)
	show, _ := h.subscribe(t, f, f.friendTok, h.cleanURL)
	type results struct {
		Results []struct {
			Title      string
			Subscribed bool
			PodcastID  int64 `json:"podcast_id"`
		}
	}
	var res results
	r := f.do("GET", "/api/v1/podcasts/search?q=walk", f.friendTok, nil)
	r.json(t, &res)
	if r.code != 200 || len(res.Results) != 2 || res.Results[0].Subscribed || !res.Results[1].Subscribed || res.Results[1].PodcastID != show ||
		strings.Contains(string(r.body), `"podcast_id":0`) {
		t.Fatalf("friend's search: %d %s", r.code, r.body)
	}
	res = results{}
	f.do("GET", "/api/v1/podcasts/search?q=walk", f.adminTok, nil).json(t, &res)
	if len(res.Results) != 2 {
		t.Fatalf("the admin's search: %+v", res)
	}
	for _, x := range res.Results {
		if x.Subscribed || x.PodcastID != 0 {
			t.Fatalf("the admin sees the friend's subscription: %+v", res)
		}
	}
}

// A search Apple answered but this server's database failed to mark is the
// server's fault: 500 internal, never "the directory did not answer". Apple
// failing is still 502.
func TestPodcastSearchStoreFailureIsInternal(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := withPodcasts(t, f)
	if _, err := f.db.Exec(`ALTER TABLE podcast_subscriptions RENAME TO podcast_subscriptions_gone`); err != nil {
		t.Fatal(err)
	}
	r := f.do("GET", "/api/v1/podcasts/search?q=walk", f.friendTok, nil)
	if r.code != 500 || !strings.Contains(string(r.body), `"internal"`) {
		t.Fatalf("store failure: %d %s", r.code, r.body)
	}
	if _, err := f.db.Exec(`ALTER TABLE podcast_subscriptions_gone RENAME TO podcast_subscriptions`); err != nil {
		t.Fatal(err)
	}
	h.srv.Close() // Apple is gone
	r = f.do("GET", "/api/v1/podcasts/search?q=walk", f.friendTok, nil)
	if r.code != 502 || !strings.Contains(string(r.body), `"search_failed"`) {
		t.Fatalf("Apple failure: %d %s", r.code, r.body)
	}
}
