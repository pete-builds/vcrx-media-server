package lma

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pete-builds/vcrx-media-server/server/internal/podcasts"
)

// fakeArchive answers like archive.org for one band's collection, "TestBand",
// with two recordings: a soundboard marked stream_only and an item from
// outside the etree collection.
type fakeArchive struct {
	srv       *httptest.Server
	lastQuery atomic.Value // the q of the last advanced search
	lastSort  atomic.Value
	metaHits  atomic.Int32
	lastRange atomic.Value
	redirect  string // when set, a download answers 302 to it
}

const showMeta = `{"metadata":{"identifier":"tb1999-04-01.sbd","mediatype":"etree","title":"Test Band Live at Hall on 1999-04-01",
 "creator":"Test Band","date":"1999-04-01","venue":["Hall","Other"],"coverage":"Town, ST","source":"Soundboard",
 "collection":["TestBand","etree","stream_only"]},
 "files":[
  {"name":"tb1999-04-01t02.mp3","format":"VBR MP3","title":"Second Song","track":"2","length":"03:05"},
  {"name":"tb1999-04-01t01.mp3","format":"VBR MP3","title":"First Song","track":"1/2","length":"61.5"},
  {"name":"tb1999-04-01t01.flac","format":"Flac","title":"First Song","track":"1"},
  {"name":"sub dir/tb1999-04-01t03 encore.mp3","format":"VBR MP3","track":"3","length":"1:02:03"},
  {"name":"../escape.mp3","format":"VBR MP3","track":"4"}
 ]}`

func newFake(t *testing.T) *fakeArchive {
	f := &fakeArchive{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/advancedsearch.php":
			q := r.URL.Query()
			f.lastQuery.Store(q.Get("q"))
			f.lastSort.Store(q.Get("sort[]"))
			var docs []map[string]any
			switch {
			case strings.Contains(q.Get("q"), "mediatype:collection"):
				docs = []map[string]any{{"identifier": "TestBand", "title": "Test Band", "item_count": 42},
					{"identifier": "bad id!", "title": "Bad"}}
			case strings.Contains(q.Get("q"), "year:"):
				docs = []map[string]any{{"identifier": "tb1999-04-01.sbd", "date": "1999-04-01T00:00:00Z", "venue": "Hall",
					"coverage": "Town, ST", "source": "Soundboard", "avg_rating": 4.5}}
			case strings.Contains(q.Get("q"), "collection:Empty"):
			case q.Get("sort[]") == "date asc":
				docs = []map[string]any{{"date": "1990-01-01T00:00:00Z", "creator": "Test Band"}}
			default:
				docs = []map[string]any{{"date": "2004-12-31T00:00:00Z", "creator": "Test Band"}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"numFound": len(docs), "docs": docs}})
		case r.URL.Path == "/metadata/tb1999-04-01.sbd":
			f.metaHits.Add(1)
			_, _ = io.WriteString(w, showMeta)
		case r.URL.Path == "/metadata/etree-not-recording":
			_, _ = io.WriteString(w, `{"metadata":{"mediatype":"collection","collection":["etree"]},"files":[{"name":"a.mp3","format":"VBR MP3"}]}`)
		case r.URL.Path == "/metadata/recording-not-etree":
			_, _ = io.WriteString(w, `{"metadata":{"mediatype":"etree","collection":["opensource_audio"]},"files":[{"name":"a.mp3","format":"VBR MP3"}]}`)
		case r.URL.Path == "/metadata/not-etree":
			_, _ = io.WriteString(w, `{"metadata":{"identifier":"not-etree","mediatype":"movies","collection":["feature_films"]},"files":[]}`)
		case strings.HasPrefix(r.URL.Path, "/metadata/"):
			_, _ = io.WriteString(w, `{}`)
		case strings.HasPrefix(r.URL.Path, "/download/"):
			if f.redirect != "" {
				http.Redirect(w, r, f.redirect, http.StatusFound)
				return
			}
			f.lastRange.Store(r.Header.Get("Range"))
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Header().Set("X-Path", r.URL.EscapedPath())
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.WriteString(w, "ID3")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeArchive) client() *Client {
	u, _ := url.Parse(f.srv.URL)
	return New(f.srv.URL, podcasts.Guard{AllowHosts: []string{u.Host}})
}

func TestArtists(t *testing.T) {
	f := newFake(t)
	c := f.client()
	got, err := c.Artists(context.Background(), `Test "Band") OR collection:(x`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != (Artist{ID: "TestBand", Name: "Test Band", Shows: 42}) {
		t.Fatalf("artists = %+v, want only TestBand (the bad identifier dropped)", got)
	}
	// What someone types reaches the search only as plain lower-case words.
	want := "collection:etree AND mediatype:collection AND title:(test AND band AND or AND collection AND x)"
	if q := f.lastQuery.Load(); q != want {
		t.Fatalf("query = %q\nwant    %q", q, want)
	}
	if s := f.lastSort.Load(); s != "downloads desc" {
		t.Fatalf("sort = %q", s)
	}
	if got, err := c.Artists(context.Background(), " ()*: "); err != nil || len(got) != 0 {
		t.Fatalf("no words = %v, %v", got, err)
	}
}

func TestYearsAndShows(t *testing.T) {
	f := newFake(t)
	c := f.client()
	y, err := c.Years(context.Background(), "TestBand")
	if err != nil || y != (ArtistYears{ID: "TestBand", Name: "Test Band", FirstYear: 1990, LastYear: 2004}) {
		t.Fatalf("years = %+v %v", y, err)
	}
	if _, err := c.Years(context.Background(), "Empty"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a band with no recordings = %v", err)
	}
	shows, err := c.Shows(context.Background(), "TestBand", 1999)
	if err != nil || len(shows) != 1 {
		t.Fatalf("shows = %+v %v", shows, err)
	}
	want := Recording{ID: "tb1999-04-01.sbd", Date: "1999-04-01", Venue: "Hall", Location: "Town, ST", Source: "Soundboard", Rating: 4.5}
	if shows[0] != want {
		t.Fatalf("show = %+v", shows[0])
	}
	if q := f.lastQuery.Load(); q != "collection:TestBand AND mediatype:etree AND year:1999" {
		t.Fatalf("query = %q", q)
	}
	for _, bad := range []string{"Test Band", "x) OR (y", ""} {
		if _, err := c.Years(context.Background(), bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("years of %q = %v", bad, err)
		}
		if _, err := c.Shows(context.Background(), bad, 1999); !errors.Is(err, ErrNotFound) {
			t.Errorf("shows of %q = %v", bad, err)
		}
	}
	if _, err := c.Shows(context.Background(), "TestBand", 10); !errors.Is(err, ErrNotFound) {
		t.Errorf("year 10 = %v", err)
	}
}

func TestShow(t *testing.T) {
	f := newFake(t)
	c := f.client()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	c.Now = func() time.Time { return now }
	s, err := c.Show(context.Background(), "tb1999-04-01.sbd")
	if err != nil {
		t.Fatal(err)
	}
	if s.ArtistID != "TestBand" || s.Artist != "Test Band" || s.Venue != "Hall" || s.Date != "1999-04-01" || !s.StreamOnly {
		t.Fatalf("show = %+v", s)
	}
	// Only the MP3 copies, in track order, lengths in seconds; a file whose
	// name climbs out of the item is never a track.
	var got []string
	for _, tr := range s.Tracks {
		got = append(got, fmt.Sprintf("%d %s %g", tr.N, tr.Title, tr.DurationS))
	}
	want := []string{"1 First Song 61.5", "2 Second Song 185", "3 tb1999-04-01t03 encore 3723"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("tracks = %q\nwant     %q", got, want)
	}
	// The second read within the hour comes from the cache; after it, from archive.org.
	_, _ = c.Show(context.Background(), "tb1999-04-01.sbd")
	if n := f.metaHits.Load(); n != 1 {
		t.Fatalf("metadata fetched %d times, want 1", n)
	}
	now = now.Add(61 * time.Minute)
	_, _ = c.Show(context.Background(), "tb1999-04-01.sbd")
	if n := f.metaHits.Load(); n != 2 {
		t.Fatalf("metadata fetched %d times after an hour, want 2", n)
	}
	// Both halves count: in the etree collection, and a recording (mediatype etree).
	for _, id := range []string{"not-etree", "etree-not-recording", "recording-not-etree", "missing", "../x", "a/b"} {
		if _, err := c.Show(context.Background(), id); !errors.Is(err, ErrNotFound) {
			t.Errorf("show %q = %v, want not found", id, err)
		}
	}
}

func TestOpenTrack(t *testing.T) {
	f := newFake(t)
	c := f.client()
	resp, err := c.OpenTrack(context.Background(), "tb1999-04-01.sbd", 3, http.MethodGet, "bytes=0-99")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || f.lastRange.Load() != "bytes=0-99" {
		t.Fatalf("status %d range %v", resp.StatusCode, f.lastRange.Load())
	}
	if p := resp.Header.Get("X-Path"); p != "/download/tb1999-04-01.sbd/sub%20dir/tb1999-04-01t03%20encore.mp3" {
		t.Fatalf("path = %q", p)
	}
	// openErr opens a track that should fail, closing any body that came back.
	openErr := func(id string, n int) error {
		resp, err := c.OpenTrack(context.Background(), id, n, http.MethodGet, "")
		if resp != nil {
			_ = resp.Body.Close()
		}
		return err
	}
	for _, n := range []int{0, 4, -1} {
		if err := openErr("tb1999-04-01.sbd", n); !errors.Is(err, ErrNotFound) {
			t.Errorf("track %d = %v", n, err)
		}
	}
	if err := openErr("not-etree", 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("track of a non-etree item = %v", err)
	}
	// archive.org redirects every download to a storage node; one that points
	// at a private address is refused, as for podcasts.
	f.redirect = "http://10.9.9.9/x.mp3"
	if err := openErr("tb1999-04-01.sbd", 1); !podcasts.Refused(err) {
		t.Fatalf("redirect to a private address = %v, want refused", err)
	}
}

// The real archive.org, with no allowance for loopback, is reachable only at
// public addresses: a client pointed at loopback is refused before it dials.
func TestGuardRefusesLoopbackBase(t *testing.T) {
	f := newFake(t)
	c := New(f.srv.URL, podcasts.Guard{})
	if _, err := c.Artists(context.Background(), "test"); !podcasts.Refused(err) {
		t.Fatalf("loopback archive = %v, want refused", err)
	}
}

// archive.org's metadata can be odd; each oddity still gives a usable answer.
func TestQuirks(t *testing.T) {
	var meta atomic.Value
	var stall atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stall.Load() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"metadata":`)
			w.(http.Flusher).Flush()
			<-r.Context().Done() // never finishes the body
			return
		}
		if r.URL.Path == "/advancedsearch.php" {
			q := r.URL.Query()
			if !strings.Contains(q.Get("q"), "date:[1900-01-01 TO 2200-12-31]") {
				t.Errorf("year bounds asked for undated recordings too: %q", q.Get("q"))
			}
			date := "0000-00-00"
			if q.Get("sort[]") == "date asc" {
				date = "1990-01-01T00:00:00Z"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"docs": []map[string]any{{"date": date}}}})
			return
		}
		_, _ = io.WriteString(w, meta.Load().(string))
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	c := New(srv.URL, podcasts.Guard{AllowHosts: []string{u.Host}})
	ctx := context.Background()

	// A year that is not a real year never reaches the picker.
	if y, err := c.Years(ctx, "Odd"); !errors.Is(err, ErrUpstream) {
		t.Fatalf("a recording dated 0000 = %+v, %v; want an upstream error", y, err)
	}

	tracks := func(id, files string) []string {
		t.Helper()
		meta.Store(`{"metadata":{"mediatype":"etree","collection":"etree"},"files":[` + files + `]}`)
		s, err := c.Show(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, tr := range s.Tracks {
			out = append(out, fmt.Sprintf("%s %g", tr.Title, tr.DurationS))
		}
		return out
	}
	// Numbers that restart on each disc, or are missing on one track, give way
	// to file-name order for the whole recording.
	got := tracks("discs", `{"name":"x-d2t01.mp3","format":"VBR MP3","title":"D2 One","track":"1"},
		{"name":"x-d1t02.mp3","format":"VBR MP3","title":"D1 Two","track":"2"},
		{"name":"x-d1t01.mp3","format":"VBR MP3","title":"D1 One","track":"1"}`)
	if strings.Join(got, "|") != "D1 One 0|D1 Two 0|D2 One 0" {
		t.Errorf("restarting numbers: %q", got)
	}
	got = tracks("gaps", `{"name":"b.mp3","format":"VBR MP3","title":"B","track":"1"},
		{"name":"c.mp3","format":"VBR MP3","title":"C"},
		{"name":"a.mp3","format":"VBR MP3","title":"A","track":"2"}`)
	if strings.Join(got, "|") != "A 0|B 0|C 0" {
		t.Errorf("a missing number: %q", got)
	}
	// NaN and Inf, which strconv reads and JSON cannot write, become 0.
	got = tracks("nan", `{"name":"a.mp3","format":"VBR MP3","title":"A","track":"1","length":"NaN"},
		{"name":"b.mp3","format":"VBR MP3","title":"B","track":"2","length":"Inf"},
		{"name":"c.mp3","format":"VBR MP3","title":"C","track":"3","length":"1e308:0"}`)
	if strings.Join(got, "|") != "A 0|B 0|C 0" {
		t.Errorf("non-finite lengths: %q", got)
	}
	if b, err := json.Marshal(Recording{Rating: flt(json.RawMessage(`"Inf"`))}); err != nil || !strings.Contains(string(b), `"rating":0`) {
		t.Errorf("an Inf rating: %s %v", b, err)
	}

	// An answer that stalls after its headers ends at the lookup deadline.
	old := lookupTimeout
	lookupTimeout = 200 * time.Millisecond
	t.Cleanup(func() { lookupTimeout = old })
	stall.Store(true)
	// Cancelled before the server's own cleanup (cleanups run last-in first),
	// so a lost deadline cannot leave Close waiting on the stalled handler.
	sctx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() {
		_, err := c.Show(sctx, "stalls")
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrUpstream) {
			t.Fatalf("a stalled answer = %v, want an upstream error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a stalled answer still waiting after 5 s: the lookup deadline is gone")
	}
}

// A file name inside an item is escaped part by part, so # and ? stay part
// of the name instead of starting a fragment or a query.
func TestEscapePath(t *testing.T) {
	if got := escapePath("set #2/t04 a#b?.mp3"); got != "set%20%232/t04%20a%23b%3F.mp3" {
		t.Fatalf("escapePath = %q", got)
	}
}

// The cache holds cacheSize recordings and drops the oldest first.
func TestCacheEviction(t *testing.T) {
	var hits sync.Map
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := hits.LoadOrStore(r.URL.Path, new(atomic.Int32))
		n.(*atomic.Int32).Add(1)
		_, _ = io.WriteString(w, `{"metadata":{"mediatype":"etree","collection":"etree"},"files":[]}`)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	c := New(srv.URL, podcasts.Guard{AllowHosts: []string{u.Host}})
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	c.Now = func() time.Time { clock = clock.Add(time.Second); return clock }
	old := cacheSize
	cacheSize = 2
	t.Cleanup(func() { cacheSize = old })
	for _, id := range []string{"a", "b", "c", "b", "a"} {
		if _, err := c.Show(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	count := func(id string) int32 {
		n, ok := hits.Load("/metadata/" + id)
		if !ok {
			return 0
		}
		return n.(*atomic.Int32).Load()
	}
	// a, b, c: c evicts a (the oldest). b is still cached; a is fetched again.
	if count("a") != 2 || count("b") != 1 || count("c") != 1 {
		t.Fatalf("fetches a=%d b=%d c=%d, want 2 1 1", count("a"), count("b"), count("c"))
	}
}
