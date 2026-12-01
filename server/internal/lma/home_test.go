package lma

import (
	"context"
	"encoding/json"
	"errors"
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

// homeArchive answers the front page's searches like archive.org: each sort
// gives its own row, so a test can tell the rows apart, and failSort makes one
// sort's search fail. It records every query it is asked.
type homeArchive struct {
	srv      *httptest.Server
	mu       sync.Mutex
	queries  []string
	searches atomic.Int32
	failSort atomic.Value // a sort[] whose search answers 503; "*" fails every search
	images   atomic.Int32
	imageHdr atomic.Value // Content-Type the image answers with
	imageLen atomic.Int32 // bytes of image body
}

func newHomeArchive(t *testing.T) (*homeArchive, *Client) {
	t.Helper()
	a := &homeArchive{}
	a.failSort.Store("")
	a.imageHdr.Store("image/jpeg; charset=UTF-8")
	a.imageLen.Store(100)
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/advancedsearch.php":
			a.searches.Add(1)
			q, sortBy := r.URL.Query().Get("q"), r.URL.Query().Get("sort[]")
			a.mu.Lock()
			a.queries = append(a.queries, q+" | "+sortBy)
			a.mu.Unlock()
			if f := a.failSort.Load().(string); f == "*" || (f != "" && f == sortBy) {
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
			var docs []map[string]any
			switch {
			case strings.Contains(q, "mediatype:collection"):
				// archive.org answers in its own order; the page keeps the configured one.
				docs = []map[string]any{
					{"identifier": "SecondBand", "title": "Second Band", "item_count": 7},
					{"identifier": "FirstBand", "title": "First Band", "item_count": 1204},
				}
			case sortBy == "publicdate desc":
				docs = []map[string]any{{"identifier": "fb2026-11-30.aud", "creator": "First Band", "date": "2026-11-30T00:00:00Z",
					"venue": "Pier Hall", "coverage": "Port Town", "collection": []string{"etree", "FirstBand"},
					"publicdate": "2026-12-01T03:02:57Z", "downloads": 3, "week": 3}}
			case sortBy == "week desc" && strings.Contains(q, "collection:("):
				docs = []map[string]any{{"identifier": "sb2026-10-23", "creator": "Second Band", "date": "2026-10-23",
					"collection": []string{"stream_only", "etree", "SecondBand"}, "downloads": 3556, "week": 3556}}
			case sortBy == "week desc":
				docs = []map[string]any{
					{"identifier": "ob2026-11-01", "creator": "Other Band", "collection": []string{"etree", "OtherBand"}, "week": 900},
					{"identifier": "bad id!", "creator": "Bad"},
				}
			case sortBy == "downloads desc":
				docs = []map[string]any{{"identifier": "fb1977-05-08.sbd", "creator": "First Band", "date": "1977-05-08T00:00:00Z",
					"collection": "FirstBand", "downloads": 1463686, "week": "120"}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"numFound": len(docs), "docs": docs}})
		case strings.HasPrefix(r.URL.Path, "/services/img/"):
			a.images.Add(1)
			switch strings.TrimPrefix(r.URL.Path, "/services/img/") {
			case "missing":
				http.NotFound(w, r)
			case "moved":
				http.Redirect(w, r, "/services/img/FirstBand", http.StatusFound)
			default:
				w.Header().Set("Content-Type", a.imageHdr.Load().(string))
				_, _ = w.Write([]byte(strings.Repeat("x", int(a.imageLen.Load()))))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(a.srv.Close)
	u, _ := url.Parse(a.srv.URL)
	c := New(a.srv.URL, podcasts.Guard{AllowHosts: []string{u.Host}})
	c.Featured = []string{"FirstBand", "SecondBand", "MissingBand", "firstband", "bad id!", "OR"}
	return a, c
}

func TestHomeRows(t *testing.T) {
	a, c := newHomeArchive(t)
	h, err := c.Home(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Configured order, a band archive.org does not have left out, the
	// duplicate, the invalid id and the query word never asked about.
	if len(h.Featured) != 2 || h.Featured[0] != (Artist{ID: "FirstBand", Name: "First Band", Shows: 1204}) || h.Featured[1].ID != "SecondBand" {
		t.Fatalf("featured = %+v", h.Featured)
	}
	if len(h.Recent) != 1 || h.Recent[0] != (Upload{ID: "fb2026-11-30.aud", Artist: "First Band", ArtistID: "FirstBand", Date: "2026-11-30",
		Venue: "Pier Hall", Location: "Port Town", Added: "2026-12-01", Plays: 3, PlaysWeek: 3}) {
		t.Fatalf("recent = %+v", h.Recent)
	}
	if len(h.Week) != 1 || h.Week[0].ArtistID != "SecondBand" || h.Week[0].PlaysWeek != 3556 {
		t.Fatalf("week = %+v", h.Week)
	}
	if len(h.AllTime) != 1 || h.AllTime[0].ArtistID != "FirstBand" || h.AllTime[0].Plays != 1463686 || h.AllTime[0].PlaysWeek != 120 {
		t.Fatalf("all time = %+v", h.AllTime)
	}
	// Trending is the whole archive: a band that is not featured is named by its own collection.
	if len(h.Trending) != 1 || h.Trending[0].ArtistID != "OtherBand" {
		t.Fatalf("trending = %+v", h.Trending)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.queries) != 5 {
		t.Fatalf("%d searches, want 5: %q", len(a.queries), a.queries)
	}
	for _, q := range a.queries {
		if strings.Contains(q, "collection:(") && !strings.Contains(q, "collection:(FirstBand OR SecondBand OR MissingBand) AND mediatype:etree") {
			t.Errorf("featured rows asked %q", q)
		}
		if strings.Contains(q, "bad id") || strings.Contains(q, " OR OR") || strings.Contains(q, "firstband") {
			t.Errorf("an invalid, duplicate or operator id reached archive.org: %q", q)
		}
	}
}

func TestHomeCachedAndPartial(t *testing.T) {
	a, c := newHomeArchive(t)
	now := time.Unix(1_800_000_000, 0)
	c.Now = func() time.Time { return now }

	// One row failing leaves it empty; the rest of the page still comes back,
	// kept only for homeRetry, so a struggling archive.org is not asked again on every visit.
	a.failSort.Store("week desc")
	h, err := c.Home(context.Background())
	if err != nil || len(h.Week) != 0 || len(h.Trending) != 0 || len(h.Recent) != 1 || len(h.Featured) != 2 {
		t.Fatalf("partial = %+v, %v", h, err)
	}
	a.failSort.Store("")
	before := a.searches.Load()
	if h, _ = c.Home(context.Background()); len(h.Week) != 0 || a.searches.Load() != before {
		t.Fatalf("a partial page was not kept for homeRetry: week %+v, %d searches", h.Week, a.searches.Load()-before)
	}
	now = now.Add(homeRetry + time.Second)
	if h, _ = c.Home(context.Background()); len(h.Week) != 1 || a.searches.Load() != before+5 {
		t.Fatalf("a partial page was kept past homeRetry: week %+v, %d searches", h.Week, a.searches.Load()-before)
	}
	// A complete page is kept for homeTTL, then built again.
	before = a.searches.Load()
	now = now.Add(homeTTL - time.Second)
	if _, err := c.Home(context.Background()); err != nil || a.searches.Load() != before {
		t.Fatalf("not cached: %v, %d searches", err, a.searches.Load()-before)
	}
	now = now.Add(2 * time.Second)
	if _, err := c.Home(context.Background()); err != nil || a.searches.Load() != before+5 {
		t.Fatalf("not rebuilt after homeTTL: %v", err)
	}
	// A new featured list is a new page.
	before = a.searches.Load()
	c.Featured = []string{"SecondBand"}
	if h, _ := c.Home(context.Background()); a.searches.Load() != before+5 || len(h.Featured) != 1 || h.Featured[0].ID != "SecondBand" {
		t.Fatalf("featured change not rebuilt: %+v", h.Featured)
	}
	// Every search failing is an error, and the error too is kept for homeRetry.
	a.failSort.Store("*")
	c.Featured = []string{"FirstBand"}
	if _, err := c.Home(context.Background()); !errors.Is(err, ErrUpstream) {
		t.Fatalf("all failed = %v", err)
	}
	before = a.searches.Load()
	if _, err := c.Home(context.Background()); !errors.Is(err, ErrUpstream) || a.searches.Load() != before {
		t.Fatalf("the failure was not kept: %v, %d searches", err, a.searches.Load()-before)
	}
	a.failSort.Store("")
	now = now.Add(homeRetry + time.Second)
	if _, err := c.Home(context.Background()); err != nil || a.searches.Load() == before {
		t.Fatalf("not tried again after homeRetry: %v", err)
	}
}

// A visitor who leaves while the page is built gets nothing kept.
func TestHomeCanceledIsNotKept(t *testing.T) {
	a, c := newHomeArchive(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Home(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled = %v", err)
	}
	before := a.searches.Load()
	if h, err := c.Home(context.Background()); err != nil || len(h.Featured) != 2 || a.searches.Load() != before+5 {
		t.Fatalf("a canceled build was kept: %+v, %v", h, err)
	}
}

func TestHomeWithNoFeaturedBands(t *testing.T) {
	a, c := newHomeArchive(t)
	c.Featured = nil
	h, err := c.Home(context.Background())
	if err != nil || len(h.Trending) != 1 || len(h.Featured)+len(h.Recent)+len(h.Week)+len(h.AllTime) != 0 || a.searches.Load() != 1 {
		t.Fatalf("no featured = %+v, %v, %d searches", h, err, a.searches.Load())
	}
	if h.Featured == nil || h.Recent == nil {
		t.Fatal("empty rows must be [] in JSON, not null")
	}
}

func TestDefaultFeaturedIsUsable(t *testing.T) {
	c := New("", podcasts.Guard{})
	if got := c.featured(); len(got) != len(DefaultFeatured) || len(got) > MaxFeatured {
		t.Fatalf("default featured: %d usable of %d (max %d)", len(got), len(DefaultFeatured), MaxFeatured)
	}
	// The client keeps its own copy, so changing one never changes the default.
	c.Featured[0] = "Changed"
	if DefaultFeatured[0] == "Changed" {
		t.Fatal("DefaultFeatured shared with a client")
	}
}

func TestImage(t *testing.T) {
	a, c := newHomeArchive(t)
	now := time.Unix(1_800_000_000, 0)
	c.Now = func() time.Time { return now }
	ctx := context.Background()

	body, ctype, err := c.Image(ctx, "FirstBand")
	if err != nil || ctype != "image/jpeg" || len(body) != 100 {
		t.Fatalf("image = %d bytes %q %v", len(body), ctype, err)
	}
	// Kept a day.
	if _, _, err := c.Image(ctx, "FirstBand"); err != nil || a.images.Load() != 1 {
		t.Fatalf("not cached: %v, %d fetches", err, a.images.Load())
	}
	now = now.Add(imageTTL + time.Second)
	if _, _, _ = c.Image(ctx, "FirstBand"); a.images.Load() != 2 {
		t.Fatalf("not fetched again after a day: %d", a.images.Load())
	}
	// A redirect within archive.org is followed.
	if _, _, err := c.Image(ctx, "moved"); err != nil {
		t.Fatalf("redirect: %v", err)
	}
	if _, _, err := c.Image(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing = %v", err)
	}
	for _, id := range []string{"bad id!", "../etc", ""} {
		if _, _, err := c.Image(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q = %v, want ErrNotFound", id, err)
		}
	}
	// Anything but an image, or an image over the limit, is refused and not kept.
	for _, tc := range []struct {
		ctype string
		n     int32
	}{{"text/html", 100}, {"image/svg+xml", 100}, {"", 100}, {"image/png", maxImage + 1}, {"image/png", 0}} {
		a.imageHdr.Store(tc.ctype)
		a.imageLen.Store(tc.n)
		id := "other" + strings.NewReplacer("/", "", "+", "").Replace(tc.ctype)
		if _, _, err := c.Image(ctx, id); !errors.Is(err, ErrUpstream) {
			t.Errorf("%q of %d bytes = %v, want ErrUpstream", tc.ctype, tc.n, err)
		}
	}
}

func TestImageCacheEviction(t *testing.T) {
	old := imageCacheSize
	imageCacheSize = 2
	t.Cleanup(func() { imageCacheSize = old })
	a, c := newHomeArchive(t)
	tick := time.Unix(1_800_000_000, 0)
	c.Now = func() time.Time { tick = tick.Add(time.Second); return tick }
	for _, id := range []string{"A1", "A2", "A3"} {
		if _, _, err := c.Image(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.images) != 2 {
		t.Fatalf("cache holds %d, want 2", len(c.images))
	}
	if _, ok := c.images["A1"]; ok {
		t.Fatal("the oldest image was not the one evicted")
	}
	_ = a
}

func TestImageGuardRefusesLoopback(t *testing.T) {
	a, _ := newHomeArchive(t)
	c := New(a.srv.URL, podcasts.Guard{})
	if _, _, err := c.Image(context.Background(), "FirstBand"); !podcasts.Refused(err) {
		t.Fatalf("loopback archive = %v, want refused", err)
	}
}

// Two builds at once: one complete, then one with a failed row or none. The
// later failure never replaces the complete page while it is fresh.
func TestHomeFailedBuildKeepsAFreshCompletePage(t *testing.T) {
	_, c := newHomeArchive(t)
	now := time.Unix(1_800_000_000, 0)
	c.Now = func() time.Time { return now }
	k := strings.Join(c.featured(), " ") // the key Home itself uses
	good := Home{Featured: []Artist{{ID: "FirstBand"}}, Recent: []Upload{{ID: "r"}}}
	if h, err := c.keepHome(k, good, nil, homeTTL); err != nil || len(h.Recent) != 1 {
		t.Fatalf("keep complete = %+v, %v", h, err)
	}
	if h, err := c.keepHome(k, Home{Featured: []Artist{{ID: "FirstBand"}}}, nil, homeRetry); err != nil || len(h.Recent) != 1 {
		t.Fatalf("a partial build replaced a fresh complete page: %+v, %v", h, err)
	}
	if h, err := c.keepHome(k, Home{}, ErrUpstream, homeRetry); err != nil || len(h.Recent) != 1 {
		t.Fatalf("a failed build replaced a fresh complete page: %+v, %v", h, err)
	}
	if got, err := c.Home(context.Background()); err != nil || len(got.Recent) != 1 || got.Recent[0].ID != "r" {
		t.Fatalf("the cache lost the complete page: %+v, %v", got, err)
	}
	// A failed build for another featured list is that list's answer, even
	// with this list's complete page fresh: one list's page never answers another's.
	if h, err := c.keepHome("other", Home{}, ErrUpstream, homeRetry); !errors.Is(err, ErrUpstream) || len(h.Recent) != 0 {
		t.Fatalf("another key = %+v, %v", h, err)
	}
	// Once the complete page has expired, a partial build is kept.
	if _, err := c.keepHome(k, good, nil, homeTTL); err != nil {
		t.Fatal(err)
	}
	now = now.Add(homeTTL + time.Second)
	if h, _ := c.keepHome(k, Home{Featured: []Artist{{ID: "FirstBand"}}}, nil, homeRetry); len(h.Recent) != 0 {
		t.Fatalf("an expired page outranked a new build: %+v", h)
	}
}
