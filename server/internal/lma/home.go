package lma

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"
)

// DefaultFeatured is the bands the Live Music Archive's front page is built
// around when vcrx.yaml names none (live_music_archive.featured): jam bands
// and their neighbours, each checked to have a collection in the archive on
// 2026-11-30. Order is the order the Featured row shows them in.
var DefaultFeatured = []string{
	"GratefulDead", "WidespreadPanic", "UmphreysMcGee", "StringCheeseIncident", "moe", "DiscoBiscuits",
	"GooseBand", "Twiddle", "GiantPandaGuerillaDubSquad", "Lotus", "Dopapod", "Spafford",
	"PigeonsPlayingPingPong", "SoundTribeSector9", "Lettuce", "TheMotet", "Papadosio", "Aqueous",
	"KellerWilliams", "YonderMountainStringBand", "LeftoverSalmon", "RailroadEarth", "TeaLeafGreen",
	"DarkStarOrchestra", "Ratdog", "MaxCreek", "PerpetualGroove", "EkoostikHookah", "BrothersPast",
	"SlightlyStoopid", "ToubabKrewe", "KungFuband", "TAUKband", "Particle", "DonnatheBuffalo",
}

const (
	// homeTTL is how long the front page is kept: its rows change by the
	// hour at most, and each build is five searches of archive.org.
	homeTTL = 15 * time.Minute
	// homeRetry is how long a page with a failed row, or a failure of every
	// row, is kept: a struggling archive.org is asked again at most once a
	// minute, not on every visit.
	homeRetry = time.Minute
	// homeRows is how many recordings each row of the front page holds, and
	// perBand how many of them one band may take; a row is built from the
	// first fetchRows answers, so one band's busy week does not fill it.
	// Measured live on 2026-11-30 with the default bands: the top 100 by plays
	// this week held 4 bands (8 cards), by plays ever 8 (13 cards); the top
	// 300 filled both rows (10 and 13 bands), at 0.7 and 1.3 MB an answer.
	homeRows  = 20
	perBand   = 3
	fetchRows = 300
	// MaxFeatured bounds the featured list, which goes into one query.
	MaxFeatured = 60
	// maxImage is the largest thumbnail passed on; archive.org's are 10 to 30
	// KB, so the cache's worst case is imageCacheSize x 512 KB.
	maxImage = 512 << 10
	imageTTL = 24 * time.Hour
)

// queryWords are archive.org search's operators.
var queryWords = map[string]bool{"AND": true, "OR": true, "NOT": true, "TO": true}

// QueryWord says whether id is one of archive.org search's operators, which a
// collection name that goes into a query must not be.
func QueryWord(id string) bool { return queryWords[strings.ToUpper(id)] }

// imageCacheSize is how many thumbnails the client keeps (a var so tests can shrink it).
var imageCacheSize = 512

// Upload is one recording on the front page, with how often it is played.
type Upload struct {
	ID       string `json:"id"`
	Artist   string `json:"artist"`
	ArtistID string `json:"artist_id"`
	Date     string `json:"date"`
	Venue    string `json:"venue"`
	Location string `json:"location"`
	// Added is the day it was put in the archive.
	Added string `json:"added"`
	// Plays is archive.org's all-time count; PlaysWeek the last seven days'.
	Plays     int `json:"plays"`
	PlaysWeek int `json:"plays_week"`
}

// Home is the Live Music Archive's front page: the featured bands, then rows
// of their recordings (newest uploads, the week's most played, the most played
// ever), then what the rest of the archive plays most this week. A row holds
// at most perBand recordings of one band.
type Home struct {
	Featured []Artist `json:"featured"`
	Recent   []Upload `json:"recent"`
	Week     []Upload `json:"popular_week"`
	AllTime  []Upload `json:"all_time"`
	Trending []Upload `json:"trending"`
}

type homeCache struct {
	key  string
	home Home
	err  error
	at   time.Time
	ttl  time.Duration
}

type imageEntry struct {
	body  []byte
	ctype string
	at    time.Time
}

// featured is the client's featured list, valid ids only, each once, at most MaxFeatured.
func (c *Client) featured() []string {
	out := []string{}
	seen := map[string]bool{}
	for _, id := range c.Featured {
		if ValidID(id) && !QueryWord(id) && !seen[strings.ToLower(id)] && len(out) < MaxFeatured {
			seen[strings.ToLower(id)] = true
			out = append(out, id)
		}
	}
	return out
}

// Home builds the front page from c.Featured. A row whose search fails is
// left empty, so one slow answer does not blank the page; only when every
// search fails is it an error. A complete page is kept for homeTTL; a page
// with a failed row, or the error when every row failed, for homeRetry.
func (c *Client) Home(ctx context.Context) (Home, error) {
	ids := c.featured()
	key := strings.Join(ids, " ")
	c.mu.Lock()
	if h := c.home; h != nil && h.key == key && c.Now().Sub(h.at) < h.ttl {
		c.mu.Unlock()
		return h.home, h.err
	}
	c.mu.Unlock()

	out := Home{Featured: []Artist{}, Recent: []Upload{}, Week: []Upload{}, AllTime: []Upload{}, Trending: []Upload{}}
	fields := []string{"identifier", "creator", "date", "venue", "coverage", "collection", "downloads", "week", "publicdate"}
	type job struct {
		into  *[]Upload
		query string
		sort  string
	}
	// Trending is the rest of the archive: the featured bands are left out,
	// so it is where neighbouring bands turn up.
	trending := "collection:etree AND mediatype:etree"
	if len(ids) > 0 {
		trending += " AND NOT collection:(" + strings.Join(ids, " OR ") + ")"
	}
	jobs := []job{{&out.Trending, trending, "week desc"}}
	if len(ids) > 0 {
		in := "collection:(" + strings.Join(ids, " OR ") + ") AND mediatype:etree"
		jobs = append(jobs, job{&out.Recent, in, "publicdate desc"}, job{&out.Week, in, "week desc"}, job{&out.AllTime, in, "downloads desc"})
	}
	featured := map[string]bool{}
	for _, id := range ids {
		featured[strings.ToLower(id)] = true
	}

	var wg sync.WaitGroup
	errs := make([]error, len(jobs)+1)
	for i, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			docs, _, err := c.search(ctx, j.query, fields, j.sort, fetchRows)
			if err != nil {
				errs[i] = err
				return
			}
			*j.into = fewPerBand(uploads(docs, featured), perBand, homeRows)
		}()
	}
	if len(ids) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q := "collection:etree AND mediatype:collection AND identifier:(" + strings.Join(ids, " OR ") + ")"
			docs, _, err := c.search(ctx, q, []string{"identifier", "title", "item_count"}, "", len(ids))
			if err != nil {
				errs[len(jobs)] = err
				return
			}
			found := map[string]Artist{}
			for _, d := range docs {
				id := str(d["identifier"])
				if ValidID(id) {
					found[strings.ToLower(id)] = Artist{ID: id, Name: clip(str(d["title"]), 200), Shows: num(d["item_count"])}
				}
			}
			for _, id := range ids { // the configured order
				if a, ok := found[strings.ToLower(id)]; ok {
					out.Featured = append(out.Featured, a)
				}
			}
		}()
	}
	wg.Wait()

	failed, asked := 0, len(jobs)
	if len(ids) > 0 {
		asked++
	}
	var first error
	for _, err := range errs {
		if err != nil {
			failed++
			if first == nil {
				first = err
			}
		}
	}
	keep := func(h Home, err error, ttl time.Duration) (Home, error) { return c.keepHome(key, h, err, ttl) }
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		// The visitor left: say nothing about archive.org, and keep nothing.
		return Home{}, ctx.Err()
	case failed == asked:
		return keep(Home{}, first, homeRetry)
	case failed > 0:
		return keep(out, nil, homeRetry)
	}
	return keep(out, nil, homeTTL)
}

// keepHome stores a built page and returns what the caller should answer.
// Two visitors can build the page at once; a build with a failed row, or
// none at all, never replaces a complete page another build has just kept:
// the caller answers with that page instead.
func (c *Client) keepHome(key string, h Home, err error, ttl time.Duration) (Home, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cur := c.home; ttl != homeTTL && cur != nil && cur.key == key && cur.err == nil && cur.ttl == homeTTL && c.Now().Sub(cur.at) < cur.ttl {
		return cur.home, nil
	}
	c.home = &homeCache{key: key, home: h, err: err, at: c.Now(), ttl: ttl}
	return h, err
}

// fewPerBand keeps at most per recordings of each band, in order, up to limit.
func fewPerBand(in []Upload, per, limit int) []Upload {
	out := []Upload{}
	seen := map[string]int{}
	for _, u := range in {
		band := strings.ToLower(u.ArtistID)
		if band == "" {
			band = "\x00" + strings.ToLower(u.Artist)
		}
		if seen[band] >= per {
			continue
		}
		seen[band]++
		out = append(out, u)
		if len(out) == limit {
			break
		}
	}
	return out
}

// uploads reads search documents as front-page recordings. The band is the
// item's first featured collection, else its first that is not etree's own.
func uploads(docs []searchDoc, featured map[string]bool) []Upload {
	out := []Upload{}
	for _, d := range docs {
		id := str(d["identifier"])
		if !ValidID(id) {
			continue
		}
		colls := strs(d["collection"])
		artistID := ""
		for _, col := range colls {
			if featured[strings.ToLower(col)] && ValidID(col) {
				artistID = col
				break
			}
		}
		if artistID == "" {
			for _, col := range colls {
				if !strings.EqualFold(col, "etree") && !strings.EqualFold(col, "stream_only") && ValidID(col) {
					artistID = col
					break
				}
			}
		}
		out = append(out, Upload{ID: id, Artist: clip(str(d["creator"]), 200), ArtistID: artistID,
			Date: firstN(str(d["date"]), 10), Venue: clip(str(d["venue"]), 200), Location: clip(str(d["coverage"]), 200),
			Added: firstN(str(d["publicdate"]), 10), Plays: num(d["downloads"]), PlaysWeek: num(d["week"])})
	}
	return out
}

// imageTypes are the thumbnails passed on; anything else archive.org answers is refused.
var imageTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/gif": true, "image/webp": true}

// Image is archive.org's thumbnail for an item or a band's collection: the
// bytes and their type, kept for imageTTL. ErrNotFound for an id archive.org
// has no image for.
func (c *Client) Image(ctx context.Context, id string) ([]byte, string, error) {
	if !ValidID(id) {
		return nil, "", ErrNotFound
	}
	c.mu.Lock()
	if e, ok := c.images[id]; ok && c.Now().Sub(e.at) < imageTTL {
		c.mu.Unlock()
		return e.body, e.ctype, nil
	}
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/services/img/"+id, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "image/*")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	// archive.org answers an id it has no picture for with a redirect to its
	// own "not found" image; that is a not found here, so clients draw their own.
	case resp.StatusCode == http.StatusNotFound ||
		(resp.Request != nil && resp.Request.URL != nil && strings.HasSuffix(resp.Request.URL.Path, "/images/notfound.png")):
		return nil, "", ErrNotFound
	case resp.StatusCode != http.StatusOK:
		return nil, "", fmt.Errorf("%w: %s answered %d for an image", ErrUpstream, c.Base, resp.StatusCode)
	}
	ctype, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || !imageTypes[ctype] {
		return nil, "", fmt.Errorf("%w: an image of type %q", ErrUpstream, resp.Header.Get("Content-Type"))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxImage+1))
	if err != nil {
		return nil, "", fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	if len(body) > maxImage {
		return nil, "", fmt.Errorf("%w: an image over %d bytes", ErrUpstream, maxImage)
	}
	if len(body) == 0 {
		return nil, "", errors.Join(ErrUpstream, errors.New("an empty image"))
	}
	c.mu.Lock()
	if c.images == nil {
		c.images = map[string]imageEntry{}
	}
	if len(c.images) >= imageCacheSize {
		var oldest string
		for k, e := range c.images {
			if oldest == "" || e.at.Before(c.images[oldest].at) {
				oldest = k
			}
		}
		delete(c.images, oldest)
	}
	c.images[id] = imageEntry{body: body, ctype: ctype, at: c.Now()}
	c.mu.Unlock()
	return body, ctype, nil
}
