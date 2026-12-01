package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pete-builds/vcrx-media-server/server/internal/lma"
	"github.com/pete-builds/vcrx-media-server/server/internal/podcasts"
)

// fakeLMA answers like archive.org for one band, "TestBand", with one
// recording of two tracks. down makes every answer a 503.
type fakeLMA struct {
	srv  *httptest.Server
	down atomic.Bool
}

func withLMA(t *testing.T, f *fixture) *fakeLMA {
	t.Helper()
	a := &fakeLMA{}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.down.Load() {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/advancedsearch.php":
			q := r.URL.Query().Get("q")
			var docs []map[string]any
			switch {
			case strings.Contains(q, "mediatype:collection"):
				docs = []map[string]any{{"identifier": "TestBand", "title": "Test Band", "item_count": 1}}
			case strings.Contains(q, "collection:(TestBand) AND mediatype:etree"):
				docs = []map[string]any{{"identifier": "tb1999-04-01.sbd", "creator": "Test Band", "date": "1999-04-01T00:00:00Z",
					"collection": []string{"etree", "TestBand"}, "downloads": 12, "week": 2, "publicdate": "2026-11-30T10:00:00Z"}}
			case strings.Contains(q, "year:1999"):
				docs = []map[string]any{{"identifier": "tb1999-04-01.sbd", "date": "1999-04-01T00:00:00Z", "venue": "Hall", "source": "Soundboard"}}
			case strings.Contains(q, "collection:TestBand") && !strings.Contains(q, "year:"):
				docs = []map[string]any{{"date": "1999-04-01T00:00:00Z", "creator": "Test Band"}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"numFound": len(docs), "docs": docs}})
		case "/metadata/tb1999-04-01.sbd":
			_, _ = io.WriteString(w, `{"metadata":{"identifier":"tb1999-04-01.sbd","mediatype":"etree","title":"Test Band Live",
				"creator":"Test Band","date":"1999-04-01","collection":["TestBand","etree","stream_only"]},
				"files":[{"name":"t1.mp3","format":"VBR MP3","title":"First Song","track":"1","length":"61.5"},
				         {"name":"t2.mp3","format":"VBR MP3","title":"Second Song","track":"2","length":"03:05"},
				         {"name":"t1.flac","format":"Flac","track":"1"}]}`)
		case "/metadata/feature-film":
			_, _ = io.WriteString(w, `{"metadata":{"identifier":"feature-film","mediatype":"movies","collection":["feature_films"]},"files":[]}`)
		case "/services/img/TestBand", "/services/img/tb1999-04-01.sbd":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = io.WriteString(w, "JFIF-thumbnail")
		case "/services/img/script":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<script>alert(1)</script>")
		case "/download/tb1999-04-01.sbd/t2.mp3":
			body := "ID3-second-song-audio"
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Header().Set("Accept-Ranges", "bytes")
			if rg := r.Header.Get("Range"); rg == "bytes=0-3" {
				w.Header().Set("Content-Range", "bytes 0-3/"+strconv.Itoa(len(body)))
				w.Header().Set("Content-Length", "4")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = io.WriteString(w, body[:4])
				return
			}
			_, _ = io.WriteString(w, body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(a.srv.Close)
	u, _ := url.Parse(a.srv.URL)
	f.srv.LMA = lma.New(a.srv.URL, podcasts.Guard{AllowHosts: []string{u.Host}})
	f.srv.LMA.Featured = []string{"TestBand"}
	return a
}

func TestLMAOffAndAccountsOnly(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	me := func(tok string) bool {
		var out struct {
			On bool `json:"live_music_archive"`
		}
		f.do("GET", "/api/v1/me", tok, nil).json(t, &out)
		return out.On
	}
	if me(f.friendTok) {
		t.Fatal("offered while off")
	}
	if r := f.do("GET", "/api/v1/lma/artists?q=test", f.friendTok, nil); r.code != 404 || !strings.Contains(string(r.body), "lma_off") {
		t.Fatalf("off: %d %s", r.code, r.body)
	}
	withLMA(t, f)
	if !me(f.friendTok) {
		t.Fatal("not offered to an account")
	}
	device := f.invite(map[string]any{"name": "Den TV"})
	peer := f.linkServer(map[string]any{"name": "A friend's server"})
	for _, tok := range []string{device.token, peer.token} {
		if me(tok) {
			t.Error("offered to an invited device or linked server")
		}
		for _, rt := range f.srv.lmaRoutes() {
			path := strings.NewReplacer("{artist_id}", "TestBand", "{show_id}", "tb1999-04-01.sbd", "{n}", "1", "{id}", "TestBand").Replace(rt.Path)
			if r := f.do(rt.Method, path, tok, nil); r.code != http.StatusForbidden || (rt.Method != "HEAD" && !strings.Contains(string(r.body), "accounts_only")) {
				t.Errorf("%s %s: %d %.120s, want 403 accounts_only", rt.Method, rt.Path, r.code, r.body)
			}
		}
	}
}

func TestLMABrowseAndStream(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := withLMA(t, f)
	var artists struct{ Artists []lma.Artist }
	f.do("GET", "/api/v1/lma/artists?q=test+band", f.friendTok, nil).json(t, &artists)
	if len(artists.Artists) != 1 || artists.Artists[0].ID != "TestBand" {
		t.Fatalf("artists = %+v", artists)
	}
	var years lma.ArtistYears
	f.do("GET", "/api/v1/lma/artists/TestBand", f.friendTok, nil).json(t, &years)
	if years != (lma.ArtistYears{ID: "TestBand", Name: "Test Band", FirstYear: 1999, LastYear: 1999}) {
		t.Fatalf("years = %+v", years)
	}
	if r := f.do("GET", "/api/v1/lma/artists/NoSuchBand", f.friendTok, nil); r.code != 404 {
		t.Fatalf("a band with no recordings: %d %s", r.code, r.body)
	}
	if r := f.do("GET", "/api/v1/lma/artists/TestBand/shows", f.friendTok, nil); r.code != 400 {
		t.Fatalf("no year: %d", r.code)
	}
	var shows struct{ Shows []lma.Recording }
	f.do("GET", "/api/v1/lma/artists/TestBand/shows?year=1999", f.friendTok, nil).json(t, &shows)
	if len(shows.Shows) != 1 || shows.Shows[0].ID != "tb1999-04-01.sbd" || shows.Shows[0].Date != "1999-04-01" {
		t.Fatalf("shows = %+v", shows)
	}
	var show struct {
		ArtistID   string `json:"artist_id"`
		StreamOnly bool   `json:"stream_only"`
		Tracks     []struct {
			N         int     `json:"n"`
			Title     string  `json:"title"`
			DurationS float64 `json:"duration_s"`
			StreamURL string  `json:"stream_url"`
		}
	}
	f.do("GET", "/api/v1/lma/shows/tb1999-04-01.sbd", f.friendTok, nil).json(t, &show)
	if show.ArtistID != "TestBand" || !show.StreamOnly || len(show.Tracks) != 2 || show.Tracks[1].Title != "Second Song" ||
		show.Tracks[1].DurationS != 185 || show.Tracks[1].StreamURL != "/api/v1/lma/shows/tb1999-04-01.sbd/tracks/2/stream" {
		t.Fatalf("show = %+v", show)
	}
	// The track plays through VCRX, byte ranges passed on, as audio only.
	r := f.do("GET", show.Tracks[1].StreamURL, f.friendTok, nil, "Range", "bytes=0-3")
	if r.code != 206 || string(r.body) != "ID3-" || r.hdr.Get("Content-Range") != "bytes 0-3/21" ||
		r.hdr.Get("Content-Type") != "audio/mpeg" || !strings.Contains(r.hdr.Get("Content-Security-Policy"), "sandbox") ||
		r.hdr.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("range: %d %q %v", r.code, r.body, r.hdr)
	}
	if r := f.do("HEAD", show.Tracks[1].StreamURL, f.friendTok, nil); r.code != 200 || len(r.body) != 0 {
		t.Fatalf("head: %d %q", r.code, r.body)
	}
	for _, path := range []string{"/api/v1/lma/shows/tb1999-04-01.sbd/tracks/3/stream", "/api/v1/lma/shows/tb1999-04-01.sbd/tracks/x/stream",
		"/api/v1/lma/shows/feature-film", "/api/v1/lma/shows/feature-film/tracks/1/stream"} {
		if r := f.do("GET", path, f.friendTok, nil); r.code != 404 {
			t.Errorf("%s: %d %s, want 404", path, r.code, r.body)
		}
	}
	// archive.org answering an error for a track is a 502, never passed on.
	if r := f.do("GET", show.Tracks[0].StreamURL, f.friendTok, nil); r.code != 502 || !strings.Contains(string(r.body), "upstream_failed") {
		t.Fatalf("archive.org 404 for a track: %d %s", r.code, r.body)
	}
	// archive.org down is a 502 in words, not a 500.
	a.down.Store(true)
	if r := f.do("GET", "/api/v1/lma/artists?q=other", f.friendTok, nil); r.code != 502 || !strings.Contains(string(r.body), "archive.org did not answer") {
		t.Fatalf("archive.org down: %d %s", r.code, r.body)
	}
}

func TestLMAHome(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	withLMA(t, f)
	type upload struct {
		ID       string `json:"id"`
		ArtistID string `json:"artist_id"`
		Date     string `json:"date"`
		Added    string `json:"added"`
		Plays    int    `json:"plays"`
		ImageURL string `json:"image_url"`
	}
	var home struct {
		Featured []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			ImageURL string `json:"image_url"`
		} `json:"featured"`
		Recent      []upload `json:"recent"`
		PopularWeek []upload `json:"popular_week"`
		AllTime     []upload `json:"all_time"`
		Trending    []upload `json:"trending"`
	}
	r := f.do("GET", "/api/v1/lma/home", f.friendTok, nil)
	r.json(t, &home)
	if len(home.Featured) != 1 || home.Featured[0].ID != "TestBand" || home.Featured[0].ImageURL != "/api/v1/lma/img/TestBand" {
		t.Fatalf("featured = %+v", home.Featured)
	}
	want := upload{ID: "tb1999-04-01.sbd", ArtistID: "TestBand", Date: "1999-04-01", Added: "2026-11-30", Plays: 12, ImageURL: "/api/v1/lma/img/tb1999-04-01.sbd"}
	for name, row := range map[string][]upload{"recent": home.Recent, "popular_week": home.PopularWeek, "all_time": home.AllTime} {
		if len(row) != 1 || row[0] != want {
			t.Errorf("%s = %+v", name, row)
		}
	}
	// The whole archive's row is there even when empty: [] rather than null.
	if home.Trending == nil || !strings.Contains(string(r.body), `"trending":[]`) {
		t.Errorf("trending = %s", r.body)
	}
	// With no featured bands, the band row is [] too.
	f.srv.LMA.Featured = nil
	if r := f.do("GET", "/api/v1/lma/home", f.friendTok, nil); r.code != 200 || !strings.Contains(string(r.body), `"featured":[]`) {
		t.Errorf("no featured bands: %d %s", r.code, r.body)
	}
}

func TestLMAImage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := withLMA(t, f)
	r := f.do("GET", "/api/v1/lma/img/TestBand", f.friendTok, nil)
	if r.code != 200 || string(r.body) != "JFIF-thumbnail" || r.hdr.Get("Content-Type") != "image/jpeg" ||
		!strings.Contains(r.hdr.Get("Content-Security-Policy"), "sandbox") || r.hdr.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.HasPrefix(r.hdr.Get("Cache-Control"), "private") {
		t.Fatalf("image: %d %q %v", r.code, r.body, r.hdr)
	}
	// Something that is not an image is never passed on.
	if r := f.do("GET", "/api/v1/lma/img/script", f.friendTok, nil); r.code != 502 || strings.Contains(string(r.body), "<script>") {
		t.Fatalf("html as an image: %d %s", r.code, r.body)
	}
	for _, path := range []string{"/api/v1/lma/img/NoImage", "/api/v1/lma/img/bad%20id"} {
		if r := f.do("GET", path, f.friendTok, nil); r.code != 404 {
			t.Errorf("%s: %d %s, want 404", path, r.code, r.body)
		}
	}
	// Kept by the server: archive.org down does not take a seen thumbnail with it.
	a.down.Store(true)
	if r := f.do("GET", "/api/v1/lma/img/TestBand", f.friendTok, nil); r.code != 200 {
		t.Fatalf("cached image with archive.org down: %d", r.code)
	}
	if r := f.do("GET", "/api/v1/lma/img/tb1999-04-01.sbd", f.friendTok, nil); r.code != 502 {
		t.Fatalf("uncached image with archive.org down: %d", r.code)
	}
}
