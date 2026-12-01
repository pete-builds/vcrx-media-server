// Package lma browses and streams the Live Music Archive, the etree
// collection of live recordings on archive.org, through archive.org's public
// search and metadata APIs. Nothing is stored: VCRX looks shows up when asked
// and passes each track's audio through to the player, byte ranges and all.
//
// Only items in the etree collection are ever read or streamed, so the server
// cannot be used to read anything else from archive.org; the one exception is
// thumbnails (Image), which archive.org's image service gives for any plain
// identifier and which are passed on only as images. Only each track's MP3 copy is
// played, the file archive.org's own player streams: many bands allow their
// soundboard recordings to be streamed but not downloaded (archive.org marks
// those items stream_only and refuses their lossless originals), and VCRX
// never offers a download.
package lma

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/pete-builds/vcrx-media-server/server/internal/podcasts"
)

// DefaultBase is archive.org.
const DefaultBase = "https://archive.org"

var (
	// ErrNotFound is an artist or show that does not exist in the Live Music
	// Archive, or a track number a show does not have.
	ErrNotFound = errors.New("not found")
	// ErrUpstream is archive.org failing or answering something unreadable.
	ErrUpstream = errors.New("archive.org did not answer usefully")
)

// idRE is an archive.org identifier (an item or a collection). Checking it
// keeps every query and URL VCRX builds to one plain token.
var idRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// ValidID reports whether s can be an archive.org identifier.
func ValidID(s string) bool { return idRE.MatchString(s) }

// Client talks to archive.org. Build one with New.
type Client struct {
	Base      string
	Guard     podcasts.Guard
	HTTP      *http.Client
	Stream    *http.Client
	UserAgent string
	// Now is the clock for the caches; tests replace it.
	Now func() time.Time
	// Featured is the bands the front page (Home) is built around.
	Featured []string

	mu     sync.Mutex
	shows  map[string]cached
	home   *homeCache
	images map[string]imageEntry
}

type cached struct {
	show  Show
	files []string
	at    time.Time
}

const (
	// minYear and maxYear bound the years a band's recordings are listed by.
	minYear    = 1900
	maxYear    = 2200
	cacheTTL   = time.Hour
	maxResults = 20
	maxShows   = 1500
)

// New returns a client for base (DefaultBase when empty) whose every request
// goes through g: public addresses only, redirects checked again.
func New(base string, g podcasts.Guard) *Client {
	if base == "" {
		base = DefaultBase
	}
	return &Client{Base: strings.TrimRight(base, "/"), Guard: g, HTTP: g.Client(15 * time.Second),
		Stream: g.Client(20 * time.Second), UserAgent: "VCRX live music archive", Now: time.Now,
		Featured: append([]string(nil), DefaultFeatured...), shows: map[string]cached{}, images: map[string]imageEntry{}}
}

// Artist is a band's collection in the Live Music Archive.
type Artist struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Shows int    `json:"shows"`
}

// Recording is one recording of a show: a date can have several (an audience
// tape, a soundboard, a matrix).
type Recording struct {
	ID       string  `json:"id"`
	Date     string  `json:"date"`
	Venue    string  `json:"venue"`
	Location string  `json:"location"`
	Source   string  `json:"source"`
	Rating   float64 `json:"rating"`
}

// Track is one song of a show, numbered from 1 in play order.
type Track struct {
	N         int     `json:"n"`
	Title     string  `json:"title"`
	DurationS float64 `json:"duration_s"`
}

// Show is one recording with its tracks.
type Show struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Artist     string  `json:"artist"`
	ArtistID   string  `json:"artist_id"`
	Date       string  `json:"date"`
	Venue      string  `json:"venue"`
	Location   string  `json:"location"`
	Source     string  `json:"source"`
	StreamOnly bool    `json:"stream_only"`
	Tracks     []Track `json:"tracks"`
}

// searchWords keeps the letters and digits of what someone typed, lower case,
// so nothing they type is read by archive.org's search as query syntax (its
// operators AND, OR, NOT and TO are upper case only).
func searchWords(q string) []string {
	words := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(words) > 8 {
		words = words[:8]
	}
	for i, w := range words {
		if len(w) > 40 {
			words[i] = w[:40]
		}
	}
	return words
}

type searchDoc map[string]json.RawMessage

// search runs one advanced search and returns its documents.
func (c *Client) search(ctx context.Context, q string, fields []string, sortBy string, rows int) ([]searchDoc, int, error) {
	v := url.Values{"q": {q}, "rows": {strconv.Itoa(rows)}, "output": {"json"}}
	for _, f := range fields {
		v.Add("fl[]", f)
	}
	if sortBy != "" {
		v.Add("sort[]", sortBy)
	}
	var out struct {
		Response struct {
			NumFound int         `json:"numFound"`
			Docs     []searchDoc `json:"docs"`
		} `json:"response"`
	}
	if err := c.getJSON(ctx, c.Base+"/advancedsearch.php?"+v.Encode(), &out); err != nil {
		return nil, 0, err
	}
	return out.Response.Docs, out.Response.NumFound, nil
}

// lookupTimeout bounds a whole search or metadata read, body included: the
// guard's client limits only connecting and the wait for headers, so an
// answer that stalls part way would otherwise hold the page until the
// browser gave up. Streams have no such limit; a track plays for minutes.
var lookupTimeout = 30 * time.Second

// cacheSize is how many recordings the client keeps (a var so tests can shrink it).
var cacheSize = 256

func (c *Client) getJSON(ctx context.Context, u string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: %s answered %d", ErrUpstream, c.Base, resp.StatusCode)
	}
	// A show's metadata with every file listed runs to a few hundred KB; 8 MB
	// is far past any real answer and stops a runaway one.
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(into); err != nil {
		return fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	return nil
}

// Artists finds bands in the Live Music Archive by name, the most listened
// to first.
func (c *Client) Artists(ctx context.Context, q string) ([]Artist, error) {
	words := searchWords(q)
	if len(words) == 0 {
		return []Artist{}, nil
	}
	query := "collection:etree AND mediatype:collection AND title:(" + strings.Join(words, " AND ") + ")"
	docs, _, err := c.search(ctx, query, []string{"identifier", "title", "item_count"}, "downloads desc", maxResults)
	if err != nil {
		return nil, err
	}
	out := []Artist{}
	for _, d := range docs {
		id := str(d["identifier"])
		if !ValidID(id) {
			continue
		}
		out = append(out, Artist{ID: id, Name: clip(str(d["title"]), 200), Shows: num(d["item_count"])})
	}
	return out, nil
}

// ArtistYears is a band's name and the first and last year it has
// recordings in.
type ArtistYears struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	FirstYear int    `json:"first_year"`
	LastYear  int    `json:"last_year"`
}

// Years reads when an artist has recordings. ErrNotFound when it has none.
func (c *Client) Years(ctx context.Context, artist string) (ArtistYears, error) {
	if !ValidID(artist) {
		return ArtistYears{}, ErrNotFound
	}
	out := ArtistYears{ID: artist}
	// Only dated recordings in the years Shows answers: an undated one would
	// sort to an end and make the year picker useless.
	q := "collection:" + artist + " AND mediatype:etree AND date:[" + strconv.Itoa(minYear) + "-01-01 TO " + strconv.Itoa(maxYear) + "-12-31]"
	for i, order := range []string{"date asc", "date desc"} {
		docs, _, err := c.search(ctx, q, []string{"date", "creator"}, order, 1)
		if err != nil {
			return ArtistYears{}, err
		}
		if len(docs) == 0 {
			return ArtistYears{}, ErrNotFound
		}
		y, err := strconv.Atoi(firstN(str(docs[0]["date"]), 4))
		if err != nil || y < minYear || y > maxYear {
			return ArtistYears{}, fmt.Errorf("%w: a recording dated %q", ErrUpstream, str(docs[0]["date"]))
		}
		if i == 0 {
			out.FirstYear = y
		} else {
			out.LastYear = y
		}
		if out.Name == "" {
			out.Name = clip(str(docs[0]["creator"]), 200)
		}
	}
	if out.Name == "" {
		out.Name = artist
	}
	return out, nil
}

// Shows lists an artist's recordings in one year, in date order.
func (c *Client) Shows(ctx context.Context, artist string, year int) ([]Recording, error) {
	if !ValidID(artist) || year < minYear || year > maxYear {
		return nil, ErrNotFound
	}
	q := "collection:" + artist + " AND mediatype:etree AND year:" + strconv.Itoa(year)
	docs, _, err := c.search(ctx, q, []string{"identifier", "date", "venue", "coverage", "source", "avg_rating"}, "date asc", maxShows)
	if err != nil {
		return nil, err
	}
	out := []Recording{}
	for _, d := range docs {
		id := str(d["identifier"])
		if !ValidID(id) {
			continue
		}
		out = append(out, Recording{ID: id, Date: firstN(str(d["date"]), 10), Venue: clip(str(d["venue"]), 200),
			Location: clip(str(d["coverage"]), 200), Source: clip(str(d["source"]), 200), Rating: flt(d["avg_rating"])})
	}
	return out, nil
}

// Show reads one recording and its tracks. Anything outside the etree
// collection is ErrNotFound.
func (c *Client) Show(ctx context.Context, id string) (Show, error) {
	s, _, err := c.show(ctx, id)
	return s, err
}

func (c *Client) show(ctx context.Context, id string) (Show, []string, error) {
	if !ValidID(id) {
		return Show{}, nil, ErrNotFound
	}
	c.mu.Lock()
	if e, ok := c.shows[id]; ok && c.Now().Sub(e.at) < cacheTTL {
		c.mu.Unlock()
		return e.show, e.files, nil
	}
	c.mu.Unlock()
	var meta struct {
		Metadata map[string]json.RawMessage `json:"metadata"`
		Files    []struct {
			Name   string          `json:"name"`
			Format string          `json:"format"`
			Title  string          `json:"title"`
			Track  json.RawMessage `json:"track"`
			Length json.RawMessage `json:"length"`
		} `json:"files"`
	}
	if err := c.getJSON(ctx, c.Base+"/metadata/"+id, &meta); err != nil {
		return Show{}, nil, err
	}
	// A missing item answers {} with 200.
	if meta.Metadata == nil {
		return Show{}, nil, ErrNotFound
	}
	colls := strs(meta.Metadata["collection"])
	if !contains(colls, "etree") || str(meta.Metadata["mediatype"]) != "etree" {
		return Show{}, nil, ErrNotFound
	}
	s := Show{ID: id, Title: clip(str(meta.Metadata["title"]), 300), Artist: clip(str(meta.Metadata["creator"]), 200),
		Date: firstN(str(meta.Metadata["date"]), 10), Venue: clip(str(meta.Metadata["venue"]), 200),
		Location: clip(str(meta.Metadata["coverage"]), 200), Source: clip(str(meta.Metadata["source"]), 200),
		StreamOnly: contains(colls, "stream_only"), Tracks: []Track{}}
	for _, col := range colls {
		if col != "etree" && col != "stream_only" && ValidID(col) {
			s.ArtistID = col
			break
		}
	}
	type file struct {
		name, title string
		track       int
		length      float64
	}
	var mp3s []file
	for _, f := range meta.Files {
		if f.Format != "VBR MP3" || f.Name == "" || strings.Contains(f.Name, "..") {
			continue
		}
		mp3s = append(mp3s, file{name: f.Name, title: f.Title, track: num(f.Track), length: seconds(str(f.Length))})
	}
	// One order for the whole recording: by track number when every track has
	// one and no two share it, else by file name, which tapers number in play
	// order (gd77-05-08d1t01.mp3, d2t01 ...), so a set whose numbers restart on
	// each disc still plays disc by disc.
	byTrack := true
	seen := map[int]bool{}
	for _, f := range mp3s {
		if f.track <= 0 || seen[f.track] {
			byTrack = false
			break
		}
		seen[f.track] = true
	}
	sort.SliceStable(mp3s, func(i, j int) bool {
		if byTrack {
			return mp3s[i].track < mp3s[j].track
		}
		return mp3s[i].name < mp3s[j].name
	})
	files := make([]string, len(mp3s))
	for i, f := range mp3s {
		title := f.title
		if title == "" {
			title = strings.TrimSuffix(f.name[strings.LastIndex(f.name, "/")+1:], ".mp3")
		}
		s.Tracks = append(s.Tracks, Track{N: i + 1, Title: clip(title, 300), DurationS: f.length})
		files[i] = f.name
	}
	c.mu.Lock()
	if len(c.shows) >= cacheSize {
		var oldest string
		for k, e := range c.shows {
			if oldest == "" || e.at.Before(c.shows[oldest].at) {
				oldest = k
			}
		}
		delete(c.shows, oldest)
	}
	c.shows[id] = cached{show: s, files: files, at: c.Now()}
	c.mu.Unlock()
	return s, files, nil
}

// OpenTrack starts streaming track n (from 1) of a show: archive.org's
// answer, with the caller's byte range passed on. The caller closes the body.
func (c *Client) OpenTrack(ctx context.Context, id string, n int, method, rangeHeader string) (*http.Response, error) {
	_, files, err := c.show(ctx, id)
	if err != nil {
		return nil, err
	}
	if n < 1 || n > len(files) {
		return nil, ErrNotFound
	}
	u, err := url.Parse(c.Base + "/download/" + id + "/" + escapePath(files[n-1]))
	if err != nil {
		return nil, err
	}
	if err := c.Guard.CheckURL(u); err != nil {
		return nil, err
	}
	if method != http.MethodHead {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	if rangeHeader != "" && len(rangeHeader) < 200 {
		req.Header.Set("Range", rangeHeader)
	}
	return c.Stream.Do(req)
}

// escapePath escapes each segment of a file name inside an item, which may
// sit in a folder.
func escapePath(name string) string {
	parts := strings.Split(name, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// archive.org's fields are a string in one item and a list of strings in the
// next; str takes the first, strs takes them all.
func str(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
		return strings.TrimSpace(list[0])
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

func strs(raw json.RawMessage) []string {
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	if s := str(raw); s != "" {
		return []string{s}
	}
	return nil
}

func num(raw json.RawMessage) int {
	s := str(raw)
	if i := strings.IndexAny(s, "/ "); i >= 0 { // a track field can say "3/12"
		s = s[:i]
	}
	n, _ := strconv.Atoi(s)
	return n
}

func flt(raw json.RawMessage) float64 {
	f, _ := strconv.ParseFloat(str(raw), 64)
	return finite(f)
}

// finite turns NaN and the infinities, which strconv accepts and JSON cannot
// carry, into 0, as for a missing value.
func finite(f float64) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return f
}

// seconds reads a length as archive.org writes it: "185.34" or "03:05" or
// "1:02:03".
func seconds(s string) float64 {
	if !strings.Contains(s, ":") {
		f, _ := strconv.ParseFloat(s, 64)
		return finite(f)
	}
	var total float64
	for _, p := range strings.Split(s, ":") {
		f, err := strconv.ParseFloat(p, 64)
		if err != nil {
			return 0
		}
		total = total*60 + f
	}
	return finite(total)
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if strings.EqualFold(s, want) {
			return true
		}
	}
	return false
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// Cut on a rune boundary.
	for n > 0 && !utf8Start(s[n]) {
		n--
	}
	return s[:n]
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

func firstN(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
