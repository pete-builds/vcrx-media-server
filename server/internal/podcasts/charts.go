package podcasts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
)

// Popular podcasts by category: Apple's public top podcasts chart for each of
// its top-level genres, fetched by the server only while podcasts.search is on
// (clients never contact Apple), resolved to feed URLs, kept a few hours, and
// filtered for each viewer after the cache (a kids profile never sees a show
// Apple marks explicit). Which categories each person picked is their own
// setting, kept in podcast_categories.

// Genre is one of Apple's top-level podcast genres.
type Genre struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Genres are the categories a person may pick, by name. Each id was checked
// against Apple's chart feed for it; the server asks Apple for no other.
var Genres = []Genre{
	{1301, "Arts"},
	{1321, "Business"},
	{1303, "Comedy"},
	{1304, "Education"},
	{1483, "Fiction"},
	{1511, "Government"},
	{1512, "Health & Fitness"},
	{1487, "History"},
	{1305, "Kids & Family"},
	{1502, "Leisure"},
	{1310, "Music"},
	{1489, "News"},
	{1314, "Religion & Spirituality"},
	{1533, "Science"},
	{1324, "Society & Culture"},
	{1545, "Sports"},
	{1318, "Technology"},
	{1488, "True Crime"},
	{1309, "TV & Film"},
}

// GenreByID is the genre with this id, if it is one of Genres.
func GenreByID(id int) (Genre, bool) {
	for _, g := range Genres {
		if g.ID == id {
			return g, true
		}
	}
	return Genre{}, false
}

// ErrUnknownGenre is a genre id that is not one of Genres.
var ErrUnknownGenre = errors.New("not a podcast category")

const (
	// chartFetch is how many shows are asked of Apple per chart: more than a
	// row holds, so a kids profile's row is still full after explicit shows go.
	chartFetch = 30
	// ChartRow is the most shows a Popular row holds.
	ChartRow = 20
	// chartTTL is how long a resolved chart is kept; chartRetry how long a
	// failed one is, so a struggling Apple is asked at most once a minute.
	chartTTL   = 4 * time.Hour
	chartRetry = time.Minute
)

// ChartShow is a show in a Popular row. No artwork: a client would have to
// load it from Apple. PodcastID is the viewer's own subscription to it, when
// they have one.
type ChartShow struct {
	Title      string `json:"title"`
	Author     string `json:"author"`
	FeedURL    string `json:"feed_url"`
	Genre      string `json:"genre"`
	Explicit   bool   `json:"explicit"`
	Subscribed bool   `json:"subscribed"`
	PodcastID  int64  `json:"podcast_id,omitempty"`
}

// chartEntry is what is kept of a genre's chart: the last good chart, or
// while there has never been one, why the last fetch failed. It is fresh
// until at+ttl; then the next request starts a fetch.
type chartEntry struct {
	shows []ChartShow
	good  bool
	err   error
	at    time.Time
	ttl   time.Duration
}

// chartCall is a fetch in flight. Everyone who wants that genre while it
// runs waits for it, so Apple is asked once however many ask at once.
type chartCall struct {
	done  chan struct{}
	shows []ChartShow
	err   error
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Chart is genre's Popular row as v sees it: Apple's chart order, explicit
// shows left out for a viewer who may not see them, each show marked when v
// subscribes to it, at most ChartRow.
func (s *Service) Chart(ctx context.Context, v Viewer, genre int) ([]ChartShow, error) {
	if !s.Search {
		return nil, ErrSearchOff
	}
	if _, ok := GenreByID(genre); !ok {
		return nil, ErrUnknownGenre
	}
	shows, err := s.chart(ctx, genre)
	if err != nil {
		return nil, err
	}
	subs, err := s.Store.SubscribedFeeds(ctx, v)
	if err != nil {
		return nil, err
	}
	out := []ChartShow{}
	for _, c := range shows {
		if c.Explicit && v.NoExplicit {
			continue
		}
		if id, ok := subs[c.FeedURL]; ok {
			c.Subscribed, c.PodcastID = true, id
		}
		out = append(out, c)
		if len(out) == ChartRow {
			break
		}
	}
	return out, nil
}

// chart is genre's resolved chart for everyone, from the cache while it is
// fresh. Once it is not, one fetch runs for each genre at a time; it does not
// belong to any caller, so a caller who leaves does not end it for the rest.
// While a good chart is kept, callers get it at once and the fetch runs in
// the background: nobody waits on Apple for a chart already in hand. With no
// good chart yet, every caller waits for the fetch. A failed fetch keeps the
// last good chart, served for chartRetry before Apple is asked again; with no
// good chart yet, the failure is kept for chartRetry.
func (s *Service) chart(ctx context.Context, genre int) ([]ChartShow, error) {
	s.chartMu.Lock()
	e, kept := s.charts[genre]
	if kept && s.now().Sub(e.at) < e.ttl {
		s.chartMu.Unlock()
		return e.shows, e.err
	}
	call, running := s.chartCalls[genre]
	if !running {
		call = &chartCall{done: make(chan struct{})}
		if s.chartCalls == nil {
			s.chartCalls = map[int]*chartCall{}
		}
		s.chartCalls[genre] = call
		go s.refreshChart(context.WithoutCancel(ctx), genre, call)
	}
	s.chartMu.Unlock()
	if kept && e.good {
		return e.shows, nil
	}
	select {
	case <-call.done:
		return call.shows, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// refreshChart runs one fetch of genre's chart, keeps what it learned, and
// hands the answer to everyone waiting on call. It runs on its own goroutine,
// where a panic is not caught by the HTTP server's recovery and would end the
// process: a panic in the fetch is logged and becomes this fetch's error, and
// the call is always finished, so no waiter is left hanging.
func (s *Service) refreshChart(ctx context.Context, genre int, call *chartCall) {
	var shows []ChartShow
	err := errors.New("chart: the fetch did not finish")
	defer func() {
		if p := recover(); p != nil {
			s.log().Error("podcasts: chart fetch panicked", "genre", genre, "panic", p, "stack", string(debug.Stack()))
			shows, err = nil, fmt.Errorf("chart: internal error: %v", p)
		}
		s.keepChart(genre, call, shows, err)
	}()
	shows, err = s.fetchChart(ctx, genre)
}

// keepChart stores what a fetch of genre's chart learned, ends call, and
// wakes everyone waiting on it.
func (s *Service) keepChart(genre int, call *chartCall, shows []ChartShow, err error) {
	s.chartMu.Lock()
	defer s.chartMu.Unlock()
	if s.charts == nil {
		s.charts = map[int]chartEntry{}
	}
	prev := s.charts[genre]
	switch {
	case err == nil:
		s.charts[genre] = chartEntry{shows: shows, good: true, at: s.now(), ttl: chartTTL}
	case prev.good:
		// A failure never replaces a good chart: keep serving it, and ask
		// Apple again after chartRetry.
		s.log().Info("podcasts: chart failed, serving the last one", "genre", genre, "err", err)
		s.charts[genre] = chartEntry{shows: prev.shows, good: true, at: s.now(), ttl: chartRetry}
		shows, err = prev.shows, nil
	default:
		s.charts[genre] = chartEntry{err: err, at: s.now(), ttl: chartRetry}
	}
	call.shows, call.err = shows, err
	delete(s.chartCalls, genre)
	close(call.done)
}

// fetchChart asks Apple for genre's top podcasts, then looks their feed URLs
// up in one request. Only the genre id and the shows' Apple ids are sent.
func (s *Service) fetchChart(ctx context.Context, genre int) ([]ChartShow, error) {
	var chart struct {
		Feed struct {
			Entry json.RawMessage `json:"entry"`
		} `json:"feed"`
	}
	loc := fmt.Sprintf("%s/limit=%d/genre=%d/json", strings.TrimRight(s.ChartURL, "/"), chartFetch, genre)
	if err := s.getJSON(ctx, loc, &chart); err != nil {
		return nil, fmt.Errorf("chart: %w", err)
	}
	type entry struct {
		ID struct {
			Attributes struct {
				ID string `json:"im:id"`
			} `json:"attributes"`
		} `json:"id"`
	}
	var entries []entry
	// One entry comes as an object, not a list of one.
	if raw := strings.TrimSpace(string(chart.Feed.Entry)); strings.HasPrefix(raw, "{") {
		var e entry
		if err := json.Unmarshal(chart.Feed.Entry, &e); err != nil {
			return nil, fmt.Errorf("chart: %w", err)
		}
		entries = []entry{e}
	} else if raw != "" && raw != "null" {
		if err := json.Unmarshal(chart.Feed.Entry, &entries); err != nil {
			return nil, fmt.Errorf("chart: %w", err)
		}
	}
	var ids []string
	seen := map[int64]bool{}
	for _, e := range entries {
		id, err := strconv.ParseInt(e.ID.Attributes.ID, 10, 64)
		if err != nil || id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, strconv.FormatInt(id, 10))
		if len(ids) == chartFetch {
			break
		}
	}
	if len(ids) == 0 {
		return []ChartShow{}, nil
	}
	var found struct {
		Results []struct {
			CollectionID           int64  `json:"collectionId"`
			CollectionName         string `json:"collectionName"`
			ArtistName             string `json:"artistName"`
			FeedURL                string `json:"feedUrl"`
			PrimaryGenreName       string `json:"primaryGenreName"`
			CollectionExplicitness string `json:"collectionExplicitness"`
		} `json:"results"`
	}
	q := url.Values{"id": {strings.Join(ids, ",")}, "entity": {"podcast"}}
	if err := s.getJSON(ctx, s.LookupURL+"?"+q.Encode(), &found); err != nil {
		return nil, fmt.Errorf("lookup: %w", err)
	}
	byID := map[string]ChartShow{}
	for _, r := range found.Results {
		feed := feedKey(httpURL(r.FeedURL))
		if feed == "" || r.CollectionID <= 0 {
			continue
		}
		byID[strconv.FormatInt(r.CollectionID, 10)] = ChartShow{Title: clip(clean(r.CollectionName), maxTitle), Author: clip(clean(r.ArtistName), maxTitle),
			FeedURL: feed, Genre: clip(clean(r.PrimaryGenreName), 100), Explicit: strings.EqualFold(r.CollectionExplicitness, "explicit")}
	}
	// Each feed once, in the chart's order, as its first listing. The feed is
	// explicit if any listing of it says so: the cached chart holds the merged
	// flag, so a kids profile never sees a feed Apple flagged anywhere.
	out := []ChartShow{}
	at := map[string]int{}
	for _, id := range ids {
		c, ok := byID[id]
		if !ok {
			continue
		}
		if i, kept := at[c.FeedURL]; kept {
			out[i].Explicit = out[i].Explicit || c.Explicit
			continue
		}
		at[c.FeedURL] = len(out)
		out = append(out, c)
	}
	return out, nil
}

// feedKey is a feed URL as Subscribe stores it, so a chart show matches the
// viewer's subscription to it.
func feedKey(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	u.Fragment = ""
	return u.String()
}

// getJSON reads a JSON answer from Apple into into, at most 2 MB.
func (s *Service) getJSON(ctx context.Context, loc string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, loc, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", s.UserAgent)
	resp, err := s.Client.Do(req)
	if err != nil {
		return errors.New(reason(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("answered %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(into)
}

// Categories are the genres v picked, in the order picked, and whether v has
// chosen at all (picking none is a choice).
func (s *Service) Categories(ctx context.Context, v Viewer) ([]int, bool, error) {
	ids, chosen, err := s.Store.Categories(ctx, v.UserID)
	if err != nil {
		return nil, false, err
	}
	out := []int{}
	for _, id := range ids {
		if _, ok := GenreByID(id); ok { // a genre since dropped from the list is skipped
			out = append(out, id)
		}
	}
	return out, chosen, nil
}

// SetCategories saves v's picked genres, each once, in the order given.
// ErrUnknownGenre for an id that is not one of Genres; nothing is saved then.
func (s *Service) SetCategories(ctx context.Context, v Viewer, ids []int) ([]int, error) {
	out := []int{}
	seen := map[int]bool{}
	for _, id := range ids {
		if _, ok := GenreByID(id); !ok {
			return nil, ErrUnknownGenre
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, s.Store.SetCategories(ctx, v.UserID, out)
}
