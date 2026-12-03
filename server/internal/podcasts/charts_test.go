package podcasts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// appleCharts stands in for Apple's top podcasts chart and lookup. The chart
// lists four shows; the lookup answers in another order, leaves one without
// a feed, and adds one the chart never named.
type appleCharts struct {
	srv     *httptest.Server
	charts  atomic.Int32
	lookups atomic.Int32
	fail    atomic.Bool
	single  atomic.Bool // the chart lists one show, as an object
	mu      sync.Mutex
	asked   []string // chart paths and lookup queries, in order
	// hold, while set, keeps Comedy's (1303) chart request waiting until it
	// is closed; held tells the test each time one is waiting.
	hold atomic.Pointer[chan struct{}]
	held chan struct{}
}

// holdComedy makes Comedy's chart requests wait until release is called.
// release may be called any number of times, and runs when the test ends in
// any case, before the server closes, so a test that fails while a request is
// held fails rather than hangs in httptest.Server.Close.
func (a *appleCharts) holdComedy(t *testing.T) (release func()) {
	ch := make(chan struct{})
	a.hold.Store(&ch)
	var once sync.Once
	release = func() { once.Do(func() { close(ch) }) }
	t.Cleanup(release)
	return release
}

// within is the next value from ch, failing the test if none comes within
// five seconds: a regression that leaves something waiting fails, not hangs.
func within[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("waited 5s for %s", what)
	}
	var zero T
	return zero
}

// waitRefresh waits for genre's fetch in flight, if one is, to finish, so the
// test may move its clock without racing the fetch reading it.
func waitRefresh(t *testing.T, s *Service, genre int) {
	t.Helper()
	s.chartMu.Lock()
	call := s.chartCalls[genre]
	s.chartMu.Unlock()
	if call != nil {
		within(t, call.done, "the chart fetch in flight")
	}
}

// chartOf is genre's row for v, as "titles|err", asked on another goroutine
// so a call that waits when it should not fails the test.
func chartOf(t *testing.T, s *Service, v Viewer, genre int) string {
	t.Helper()
	got := make(chan string, 1)
	go func() {
		shows, err := s.Chart(context.Background(), v, genre)
		got <- fmt.Sprintf("%s|%v", titles(shows), err)
	}()
	return within(t, got, fmt.Sprintf("genre %d's chart", genre))
}

func newAppleCharts(t *testing.T) *appleCharts {
	t.Helper()
	a := &appleCharts{held: make(chan struct{}, 100)}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.asked = append(a.asked, r.URL.Path+"?"+r.URL.RawQuery)
		a.mu.Unlock()
		if h := a.hold.Load(); h != nil && strings.Contains(r.URL.Path, "genre=1303/") {
			a.held <- struct{}{}
			<-*h
		}
		if a.fail.Load() {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/rss/toppodcasts/"):
			a.charts.Add(1)
			if a.single.Load() {
				_, _ = io.WriteString(w, `{"feed":{"entry":{"im:name":{"label":"Lone Show"},"id":{"attributes":{"im:id":"104"}}}}}`)
				return
			}
			_, _ = io.WriteString(w, `{"feed":{"entry":[
				{"im:name":{"label":"Harbor Laughs"},"id":{"attributes":{"im:id":"101"}}},
				{"im:name":{"label":"Late Static"},"id":{"attributes":{"im:id":"102"}}},
				{"im:name":{"label":"No Feed Here"},"id":{"attributes":{"im:id":"103"}}},
				{"im:name":{"label":"Harbor Laughs again"},"id":{"attributes":{"im:id":"101"}}},
				{"im:name":{"label":"Lone Show"},"id":{"attributes":{"im:id":"104"}}},
				{"im:name":{"label":"Junk"},"id":{"attributes":{"im:id":"x"}}}]}}`)
		case r.URL.Path == "/lookup":
			a.lookups.Add(1)
			_, _ = io.WriteString(w, `{"resultCount":5,"results":[
				{"collectionId":104,"collectionName":"Lone Show","artistName":"Dee","feedUrl":"https://feeds.example.com/lone.xml#top","primaryGenreName":"Comedy","collectionExplicitness":"notExplicit"},
				{"collectionId":102,"collectionName":"Late Static","artistName":"Bob","feedUrl":"https://feeds.example.com/static.xml","primaryGenreName":"Comedy","collectionExplicitness":"explicit"},
				{"collectionId":101,"collectionName":"Harbor Laughs","artistName":"Ann","feedUrl":"https://feeds.example.com/harbor.xml","primaryGenreName":"Comedy","collectionExplicitness":"notExplicit"},
				{"collectionId":103,"collectionName":"No Feed Here","artistName":"Cy"},
				{"collectionId":999,"collectionName":"Never Charted","feedUrl":"https://feeds.example.com/never.xml"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(a.srv.Close)
	return a
}

func (a *appleCharts) requests() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.asked...)
}

// chartService is a service whose Apple is a, on a test clock.
func chartService(t *testing.T, a *appleCharts, clock *time.Time) *Service {
	t.Helper()
	s := NewService(&Store{DB: openDB(t)}, Guard{AllowHosts: []string{strings.TrimPrefix(a.srv.URL, "http://")}}, "")
	s.Search = true
	s.ChartURL, s.LookupURL = a.srv.URL+"/rss/toppodcasts", a.srv.URL+"/lookup"
	s.Now = func() time.Time { return *clock }
	return s
}

func titles(shows []ChartShow) string {
	var t []string
	for _, c := range shows {
		t = append(t, c.Title)
	}
	return strings.Join(t, ", ")
}

// A chart is Apple's order, each show once, resolved to its feed in one
// lookup; only the genre id and the shows' Apple ids are sent. It is kept
// for four hours for everyone, and a kids profile's row leaves out what
// Apple marks explicit, from the same kept chart.
func TestChartResolvesInOrderAndIsKept(t *testing.T) {
	t.Parallel()
	a := newAppleCharts(t)
	clock := time.Unix(1_800_000_000, 0)
	s := chartService(t, a, &clock)
	ctx := context.Background()

	shows, err := s.Chart(ctx, Viewer{UserID: 1}, 1303)
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(shows); got != "Harbor Laughs, Late Static, Lone Show" {
		t.Fatalf("row %q", got)
	}
	if !shows[1].Explicit || shows[0].Explicit || shows[0].FeedURL != "https://feeds.example.com/harbor.xml" || shows[0].Author != "Ann" {
		t.Fatalf("shows %+v", shows)
	}
	if shows[2].FeedURL != "https://feeds.example.com/lone.xml" {
		t.Fatalf("a fragment is not part of the feed: %q", shows[2].FeedURL)
	}
	req := a.requests()
	if len(req) != 2 || req[0] != "/rss/toppodcasts/limit=30/genre=1303/json?" || req[1] != "/lookup?entity=podcast&id=101%2C102%2C103%2C104" {
		t.Fatalf("asked Apple %q", req)
	}

	kid := Viewer{UserID: 2, NoExplicit: true}
	if shows, _ := s.Chart(ctx, kid, 1303); titles(shows) != "Harbor Laughs, Lone Show" {
		t.Fatalf("kids row %q", titles(shows))
	}
	clock = clock.Add(chartTTL - time.Second)
	if _, err := s.Chart(ctx, Viewer{UserID: 1}, 1303); err != nil || a.charts.Load() != 1 || a.lookups.Load() != 1 {
		t.Fatalf("a kept chart asked Apple again: %d charts, %d lookups, %v", a.charts.Load(), a.lookups.Load(), err)
	}
	clock = clock.Add(2 * time.Second)
	if _, err := s.Chart(ctx, Viewer{UserID: 1}, 1303); err != nil {
		t.Fatal(err)
	}
	waitRefresh(t, s, 1303)
	if a.charts.Load() != 2 {
		t.Fatalf("an old chart was not read again: %d", a.charts.Load())
	}
	// Each genre is its own chart.
	if _, err := s.Chart(ctx, Viewer{UserID: 1}, 1489); err != nil || a.charts.Load() != 3 {
		t.Fatalf("another genre: %d, %v", a.charts.Load(), err)
	}
}

// A kids profile never sees a show Apple marks explicit, however the row is
// built: from Apple or from the kept chart, first or second.
func TestChartHidesExplicitFromAKidsProfile(t *testing.T) {
	t.Parallel()
	a := newAppleCharts(t)
	clock := time.Unix(1_800_000_000, 0)
	s := chartService(t, a, &clock)
	kid := Viewer{UserID: 1, NoExplicit: true}
	for i := range 2 {
		shows, err := s.Chart(context.Background(), kid, 1303)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range shows {
			if c.Explicit || c.Title == "Late Static" {
				t.Fatalf("call %d: the kids profile sees %+v", i, c)
			}
		}
		if len(shows) != 2 {
			t.Fatalf("call %d: kids row %q", i, titles(shows))
		}
	}
	if shows, _ := s.Chart(context.Background(), Viewer{UserID: 2}, 1303); titles(shows) != "Harbor Laughs, Late Static, Lone Show" {
		t.Fatalf("a grown-up's row after the kid's: %q", titles(shows))
	}
}

// Only the listed genres are ever asked of Apple, and only while search is on.
func TestChartRefusesAnUnlistedGenreAndSearchOff(t *testing.T) {
	t.Parallel()
	a := newAppleCharts(t)
	clock := time.Unix(1_800_000_000, 0)
	s := chartService(t, a, &clock)
	for _, g := range []int{0, -1303, 1, 1300, 26, 99999, 1303 + 1<<32} {
		if _, err := s.Chart(context.Background(), Viewer{UserID: 1}, g); !errors.Is(err, ErrUnknownGenre) {
			t.Errorf("genre %d: %v", g, err)
		}
	}
	s.Search = false
	if _, err := s.Chart(context.Background(), Viewer{UserID: 1}, 1303); !errors.Is(err, ErrSearchOff) {
		t.Errorf("search off: %v", err)
	}
	if req := a.requests(); len(req) != 0 {
		t.Fatalf("asked Apple %q", req)
	}
	if len(Genres) != 19 {
		t.Fatalf("%d genres", len(Genres))
	}
	seen := map[int]bool{}
	for _, g := range Genres {
		if seen[g.ID] || g.Name == "" {
			t.Errorf("genre %+v repeated or unnamed", g)
		}
		seen[g.ID] = true
		if got, ok := GenreByID(g.ID); !ok || got != g {
			t.Errorf("GenreByID(%d) = %+v %v", g.ID, got, ok)
		}
	}
}

// A failed chart is kept for a minute, so a struggling Apple is not asked on
// every visit, then asked again.
func TestChartFailureIsRetriedAfterAMinute(t *testing.T) {
	t.Parallel()
	a := newAppleCharts(t)
	clock := time.Unix(1_800_000_000, 0)
	s := chartService(t, a, &clock)
	a.fail.Store(true)
	if _, err := s.Chart(context.Background(), Viewer{UserID: 1}, 1303); err == nil {
		t.Fatal("a failed chart answered")
	}
	a.fail.Store(false)
	if _, err := s.Chart(context.Background(), Viewer{UserID: 1}, 1303); err == nil || len(a.requests()) != 1 {
		t.Fatalf("asked again within the minute: %v %q", err, a.requests())
	}
	clock = clock.Add(chartRetry)
	if shows, err := s.Chart(context.Background(), Viewer{UserID: 1}, 1303); err != nil || len(shows) != 3 {
		t.Fatalf("after the minute: %q %v", titles(shows), err)
	}
}

// Apple sends a chart of one show as an object, not a list.
func TestChartOfOne(t *testing.T) {
	t.Parallel()
	a := newAppleCharts(t)
	a.single.Store(true)
	clock := time.Unix(1_800_000_000, 0)
	s := chartService(t, a, &clock)
	shows, err := s.Chart(context.Background(), Viewer{UserID: 1}, 1303)
	if err != nil || titles(shows) != "Lone Show" {
		t.Fatalf("%q %v", titles(shows), err)
	}
}

// A show the viewer subscribes to is marked, with their show's id, matched
// by its feed URL; another person's subscription marks nothing for them.
func TestChartMarksTheViewersSubscriptions(t *testing.T) {
	t.Parallel()
	a := newAppleCharts(t)
	clock := time.Unix(1_800_000_000, 0)
	s := chartService(t, a, &clock)
	ctx := context.Background()
	var id int64
	if err := s.Store.DB.QueryRow(`INSERT INTO podcasts (feed_url, title, added_at) VALUES ('https://feeds.example.com/lone.xml', 'Lone Show', 0) RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.Subscribe(ctx, 1, id); err != nil {
		t.Fatal(err)
	}
	shows, err := s.Chart(ctx, Viewer{UserID: 1}, 1303)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range shows {
		want := c.Title == "Lone Show"
		if c.Subscribed != want || (want && c.PodcastID != id) || (!want && c.PodcastID != 0) {
			t.Errorf("ann: %+v", c)
		}
	}
	shows, _ = s.Chart(ctx, Viewer{UserID: 2}, 1303)
	for _, c := range shows {
		if c.Subscribed || c.PodcastID != 0 {
			t.Errorf("bob sees ann's subscription: %+v", c)
		}
	}
}

// A row holds at most ChartRow shows.
func TestChartRowIsCapped(t *testing.T) {
	t.Parallel()
	var entries, results []string
	for i := 1; i <= 40; i++ {
		entries = append(entries, fmt.Sprintf(`{"id":{"attributes":{"im:id":"%d"}}}`, i))
		results = append(results, fmt.Sprintf(`{"collectionId":%d,"collectionName":"Show %d","feedUrl":"https://feeds.example.com/%d.xml"}`, i, i, i))
	}
	var lookup atomic.Value
	apple := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lookup" {
			lookup.Store(r.URL.Query().Get("id"))
			_, _ = io.WriteString(w, `{"results":[`+strings.Join(results, ",")+`]}`)
			return
		}
		_, _ = io.WriteString(w, `{"feed":{"entry":[`+strings.Join(entries, ",")+`]}}`)
	}))
	defer apple.Close()
	s := NewService(&Store{DB: openDB(t)}, Guard{AllowHosts: []string{strings.TrimPrefix(apple.URL, "http://")}}, "")
	s.Search, s.ChartURL, s.LookupURL = true, apple.URL+"/rss", apple.URL+"/lookup"
	shows, err := s.Chart(context.Background(), Viewer{UserID: 1}, 1318)
	if err != nil || len(shows) != ChartRow || shows[0].Title != "Show 1" {
		t.Fatalf("%d shows, %v", len(shows), err)
	}
	if ids, _ := lookup.Load().(string); strings.Count(ids, ",") != chartFetch-1 {
		t.Fatalf("looked up %q, want the first %d", ids, chartFetch)
	}
}

// Each person's categories are their own; picking none is a choice; an id
// not on the list saves nothing.
func TestCategoriesAreEachPersonsOwn(t *testing.T) {
	t.Parallel()
	s := NewService(&Store{DB: openDB(t)}, Guard{}, "")
	ctx := context.Background()
	ann, bob := Viewer{UserID: 1}, Viewer{UserID: 2}
	if ids, chosen, err := s.Categories(ctx, ann); err != nil || chosen || len(ids) != 0 {
		t.Fatalf("before choosing: %v %v %v", ids, chosen, err)
	}
	if got, err := s.SetCategories(ctx, ann, []int{1489, 1303, 1489}); err != nil || fmt.Sprint(got) != "[1489 1303]" {
		t.Fatalf("save: %v %v", got, err)
	}
	if ids, chosen, _ := s.Categories(ctx, ann); !chosen || fmt.Sprint(ids) != "[1489 1303]" {
		t.Fatalf("ann's: %v %v", ids, chosen)
	}
	if ids, chosen, _ := s.Categories(ctx, bob); chosen || len(ids) != 0 {
		t.Fatalf("bob has ann's: %v %v", ids, chosen)
	}
	if _, err := s.SetCategories(ctx, ann, []int{1303, 4242}); !errors.Is(err, ErrUnknownGenre) {
		t.Fatalf("unknown genre: %v", err)
	}
	if ids, _, _ := s.Categories(ctx, ann); fmt.Sprint(ids) != "[1489 1303]" {
		t.Fatalf("a refused save changed ann's: %v", ids)
	}
	if _, err := s.SetCategories(ctx, bob, nil); err != nil {
		t.Fatal(err)
	}
	if ids, chosen, _ := s.Categories(ctx, bob); !chosen || len(ids) != 0 {
		t.Fatalf("bob chose none: %v %v", ids, chosen)
	}
	// A genre since dropped from the list is skipped on reading.
	if _, err := s.Store.DB.Exec(`UPDATE podcast_categories SET genre_ids = '1303,7777' WHERE user_id = 2`); err != nil {
		t.Fatal(err)
	}
	if ids, _, _ := s.Categories(ctx, bob); fmt.Sprint(ids) != "[1303]" {
		t.Fatalf("stale genre: %v", ids)
	}
}

// Many people opening the same row at once start one fetch, not one each;
// a genre being fetched does not hold up another.
func TestChartFetchesOnceForManyCallers(t *testing.T) {
	t.Parallel()
	a := newAppleCharts(t)
	release := a.holdComedy(t)
	clock := time.Unix(1_800_000_000, 0)
	s := chartService(t, a, &clock)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if shows, err := s.Chart(context.Background(), Viewer{UserID: 1}, 1303); err != nil || len(shows) != 3 {
				t.Errorf("caller: %q %v", titles(shows), err)
			}
		}()
	}
	callersDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(callersDone)
	}()
	// Should the test fail early, let the callers finish before it ends.
	t.Cleanup(func() {
		release()
		select {
		case <-callersDone:
		case <-time.After(5 * time.Second):
		}
	})
	within(t, a.held, "Comedy's fetch to reach Apple")
	// News answers while Comedy's fetch waits.
	if got := chartOf(t, s, Viewer{UserID: 1}, 1489); got != "Harbor Laughs, Late Static, Lone Show|<nil>" {
		t.Fatalf("another genre: %q", got)
	}
	time.Sleep(100 * time.Millisecond) // the rest are waiting on the fetch in flight
	release()
	within(t, callersDone, "the 20 Comedy callers")
	if a.charts.Load() != 2 || a.lookups.Load() != 2 {
		t.Fatalf("20 callers for Comedy and one for News made %d chart and %d lookup requests, want 2 and 2", a.charts.Load(), a.lookups.Load())
	}
}

// A caller who leaves gets their own error at once, but the fetch is not
// theirs: it finishes for the others waiting, and what it found is kept.
func TestChartCallerWhoLeavesDoesNotEndTheFetch(t *testing.T) {
	t.Parallel()
	a := newAppleCharts(t)
	release := a.holdComedy(t)
	clock := time.Unix(1_800_000_000, 0)
	s := chartService(t, a, &clock)
	ctx, cancel := context.WithCancel(context.Background())
	left := make(chan error, 1)
	go func() {
		_, err := s.Chart(ctx, Viewer{UserID: 1}, 1303)
		left <- err
	}()
	within(t, a.held, "the leaver's fetch to reach Apple")
	stayed := make(chan string, 1)
	go func() {
		shows, err := s.Chart(context.Background(), Viewer{UserID: 2}, 1303)
		stayed <- fmt.Sprintf("%s %v", titles(shows), err)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	if err := within(t, left, "the leaver"); !errors.Is(err, context.Canceled) {
		t.Fatalf("the leaver got %v", err)
	}
	release()
	if got := within(t, stayed, "the one who stayed"); got != "Harbor Laughs, Late Static, Lone Show <nil>" {
		t.Fatalf("the one who stayed got %q", got)
	}
	if shows, err := s.Chart(context.Background(), Viewer{UserID: 3}, 1303); err != nil || len(shows) != 3 || a.charts.Load() != 1 {
		t.Fatalf("after: %q %v, %d chart requests", titles(shows), err, a.charts.Load())
	}
}

// When Apple fails after the chart has gone stale, the last good chart is
// served, not an error, and Apple is asked again a minute later.
func TestChartServesTheLastGoodOneWhenAppleFails(t *testing.T) {
	t.Parallel()
	a := newAppleCharts(t)
	clock := time.Unix(1_800_000_000, 0)
	s := chartService(t, a, &clock)
	ctx := context.Background()
	if _, err := s.Chart(ctx, Viewer{UserID: 1}, 1303); err != nil {
		t.Fatal(err)
	}
	a.fail.Store(true)
	clock = clock.Add(chartTTL)
	for i, step := range []time.Duration{0, chartRetry - time.Second, time.Second} {
		clock = clock.Add(step)
		shows, err := s.Chart(ctx, Viewer{UserID: 1}, 1303)
		if err != nil || titles(shows) != "Harbor Laughs, Late Static, Lone Show" {
			t.Fatalf("step %d: %q %v", i, titles(shows), err)
		}
		waitRefresh(t, s, 1303)
	}
	// Two failed asks: when it went stale, and a minute later; none between.
	if req := a.requests(); len(req) != 4 {
		t.Fatalf("asked Apple %q", req)
	}
	if shows, _ := s.Chart(ctx, Viewer{UserID: 2, NoExplicit: true}, 1303); titles(shows) != "Harbor Laughs, Lone Show" {
		t.Fatalf("kids row from the last good chart: %q", titles(shows))
	}
	a.fail.Store(false)
	clock = clock.Add(chartRetry)
	if _, err := s.Chart(ctx, Viewer{UserID: 1}, 1303); err != nil {
		t.Fatal(err)
	}
	waitRefresh(t, s, 1303)
	if a.charts.Load() != 2 {
		t.Fatalf("Apple back: %d good chart answers", a.charts.Load())
	}
}

// Once the four hours are up, the kept chart is served at once while Apple is
// asked again in the background: nobody waits on a slow Apple for a chart the
// server already has. Callers meanwhile share that one fetch, and once it
// answers they get the new chart.
func TestChartServesTheKeptChartWhileItRefreshes(t *testing.T) {
	t.Parallel()
	a := newAppleCharts(t)
	clock := time.Unix(1_800_000_000, 0)
	s := chartService(t, a, &clock)
	if got := chartOf(t, s, Viewer{UserID: 1}, 1303); got != "Harbor Laughs, Late Static, Lone Show|<nil>" {
		t.Fatalf("first: %q", got)
	}
	release := a.holdComedy(t)
	a.single.Store(true) // Apple's chart has changed
	clock = clock.Add(chartTTL)
	for i := range 5 {
		if got := chartOf(t, s, Viewer{UserID: 1}, 1303); got != "Harbor Laughs, Late Static, Lone Show|<nil>" {
			t.Fatalf("call %d while Apple is slow: %q", i, got)
		}
	}
	if got := chartOf(t, s, Viewer{UserID: 2, NoExplicit: true}, 1303); got != "Harbor Laughs, Lone Show|<nil>" {
		t.Fatalf("kids row while Apple is slow: %q", got)
	}
	within(t, a.held, "the background fetch to reach Apple")
	if req := a.requests(); len(req) != 3 {
		t.Fatalf("callers did not share one fetch: %q", req)
	}
	release()
	waitRefresh(t, s, 1303)
	if got := chartOf(t, s, Viewer{UserID: 1}, 1303); got != "Lone Show|<nil>" || a.charts.Load() != 2 {
		t.Fatalf("after the fetch: %q, %d chart answers", got, a.charts.Load())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A chart fetch runs on its own goroutine, out of reach of the HTTP server's
// recovery. A panic there becomes that fetch's error, kept for a minute like
// any failure, with nobody left waiting; a kept good chart is still served.
func TestChartFetchPanicIsAFailedFetch(t *testing.T) {
	t.Parallel()
	a := newAppleCharts(t)
	clock := time.Unix(1_800_000_000, 0)
	s := chartService(t, a, &clock)
	if got := chartOf(t, s, Viewer{UserID: 1}, 1489); got != "Harbor Laughs, Late Static, Lone Show|<nil>" {
		t.Fatalf("first: %q", got)
	}
	var panics atomic.Int32
	s.Client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		panics.Add(1)
		panic("boom")
	})}
	// No chart yet: the caller gets the panic as an error.
	if got := chartOf(t, s, Viewer{UserID: 1}, 1303); !strings.HasSuffix(got, "|chart: internal error: boom") {
		t.Fatalf("no chart yet: %q", got)
	}
	s.chartMu.Lock()
	_, inFlight := s.chartCalls[1303]
	s.chartMu.Unlock()
	if inFlight {
		t.Fatal("the panicked fetch is still in flight")
	}
	if got := chartOf(t, s, Viewer{UserID: 1}, 1303); !strings.Contains(got, "internal error") || panics.Load() != 1 {
		t.Fatalf("the failure was not kept for a minute: %q, %d fetches", got, panics.Load())
	}
	// A kept good chart is served at once, and still after its refresh panics.
	clock = clock.Add(chartTTL)
	for i := range 2 {
		if got := chartOf(t, s, Viewer{UserID: 1}, 1489); got != "Harbor Laughs, Late Static, Lone Show|<nil>" {
			t.Fatalf("call %d: %q", i, got)
		}
		waitRefresh(t, s, 1489)
	}
	if panics.Load() != 2 {
		t.Fatalf("%d fetches panicked, want 2", panics.Load())
	}
}

// A lookup's feed must be http or https; anything else is dropped.
func TestChartDropsFeedsThatAreNotHTTP(t *testing.T) {
	t.Parallel()
	apple := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lookup" {
			_, _ = io.WriteString(w, `{"results":[
				{"collectionId":1,"collectionName":"Local File","feedUrl":"file:///etc/passwd"},
				{"collectionId":2,"collectionName":"Old FTP","feedUrl":"ftp://feeds.example.com/a.xml"},
				{"collectionId":3,"collectionName":"Fine","feedUrl":"https://feeds.example.com/fine.xml"},
				{"collectionId":4,"collectionName":"Script","feedUrl":"javascript:alert(1)"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"feed":{"entry":[{"id":{"attributes":{"im:id":"1"}}},{"id":{"attributes":{"im:id":"2"}}},
			{"id":{"attributes":{"im:id":"3"}}},{"id":{"attributes":{"im:id":"4"}}}]}}`)
	}))
	defer apple.Close()
	s := NewService(&Store{DB: openDB(t)}, Guard{AllowHosts: []string{strings.TrimPrefix(apple.URL, "http://")}}, "")
	s.Search, s.ChartURL, s.LookupURL = true, apple.URL+"/rss", apple.URL+"/lookup"
	shows, err := s.Chart(context.Background(), Viewer{UserID: 1}, 1303)
	if err != nil || titles(shows) != "Fine" {
		t.Fatalf("%q %v", titles(shows), err)
	}
}

// When the chart lists one feed under two Apple ids, once explicit and once
// not, in either order, the kept chart has the feed once and explicit: a kids
// profile's row leaves it out, and anyone else's has it once, marked
// explicit, with the first listing's title.
func TestChartFeedIsExplicitIfAnyListingIs(t *testing.T) {
	t.Parallel()
	explicit := `{"collectionId":201,"collectionName":"Tide Tables (explicit)","feedUrl":"https://feeds.example.com/tide.xml","collectionExplicitness":"explicit"}`
	clean := `{"collectionId":202,"collectionName":"Tide Tables","feedUrl":"https://feeds.example.com/tide.xml#latest","collectionExplicitness":"notExplicit"}`
	for _, tc := range []struct {
		name, title string
		order       []int
	}{
		{"explicit first", "Tide Tables (explicit)", []int{201, 202, 203}},
		{"clean first", "Tide Tables", []int{202, 201, 203}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			apple := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/lookup" {
					_, _ = io.WriteString(w, `{"results":[`+explicit+`,`+clean+`,
						{"collectionId":203,"collectionName":"Salty","feedUrl":"https://feeds.example.com/salty.xml","collectionExplicitness":"notExplicit"}]}`)
					return
				}
				var entries []string
				for _, id := range tc.order {
					entries = append(entries, fmt.Sprintf(`{"id":{"attributes":{"im:id":"%d"}}}`, id))
				}
				_, _ = io.WriteString(w, `{"feed":{"entry":[`+strings.Join(entries, ",")+`]}}`)
			}))
			defer apple.Close()
			s := NewService(&Store{DB: openDB(t)}, Guard{AllowHosts: []string{strings.TrimPrefix(apple.URL, "http://")}}, "")
			s.Search, s.ChartURL, s.LookupURL = true, apple.URL+"/rss", apple.URL+"/lookup"
			kid, err := s.Chart(context.Background(), Viewer{UserID: 1, NoExplicit: true}, 1303)
			if err != nil || titles(kid) != "Salty" {
				t.Fatalf("kids row %q %v", titles(kid), err)
			}
			shows, err := s.Chart(context.Background(), Viewer{UserID: 2}, 1303)
			if err != nil || titles(shows) != tc.title+", Salty" || !shows[0].Explicit || shows[1].Explicit {
				t.Fatalf("row %+v %v", shows, err)
			}
		})
	}
}
