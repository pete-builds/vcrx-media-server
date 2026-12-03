package dlna

import (
	"context"
	"database/sql"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pete-builds/vcrx-media-server/server/internal/db"
)

// The fixture's libraries. Private is never ticked: nothing in it may ever be
// listed or served.
const (
	libMovies  = 1
	libPrivate = 2
	libTV      = 3
	libMusic   = 4
	libBooks   = 5
	// Never ticked either: a music and an audiobook library, so every kind
	// of id has an unshared case.
	libPrivMusic = 6
	libPrivBooks = 7

	movieItem     = 10 // "Harbor Lights", in Movies, with two versions
	movieVersion  = 100
	movieVersion2 = 101
	privateItem   = 20 // "Secret Film", in Private
	privateVer    = 200
	showItem      = 30
	seasonItem    = 31
	episode1      = 32
	episode2      = 33
	ep1Version    = 300
	ep2Version    = 301
	artistID      = 40
	albumID       = 41
	track1        = 42
	track2        = 43
	bookID        = 50
	bookFile1     = 51
	bookFile2     = 52
	privArtist    = 60
	privAlbum     = 61
	privTrack     = 62
	privBook      = 70
	privBookFile  = 71
)

// fileBytes is every media file's content: 256 distinct bytes, so a range
// can be checked exactly.
var fileBytes = func() []byte {
	b := make([]byte, 256)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}()

type fixture struct {
	t    *testing.T
	s    *Service
	db   *sql.DB
	dir  string
	lan  netip.Prefix
	home string // a client address inside lan
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	conn, err := db.Open(filepath.Join(dir, "vcrx.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := db.Migrate(context.Background(), conn, "", discard()); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, db: conn, dir: dir, lan: netip.MustParsePrefix("192.168.1.0/24"), home: "192.168.1.50:40000"}
	file := func(lib, rel string) string {
		p := filepath.Join(dir, lib, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, fileBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(q, args...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	for _, l := range []struct {
		id         int
		name, kind string
	}{{libMovies, "Movies", "movie"}, {libPrivate, "Private", "movie"}, {libTV, "TV", "show"}, {libMusic, "Music", "music"}, {libBooks, "Books", "audiobook"},
		{libPrivMusic, "Private Music", "music"}, {libPrivBooks, "Private Books", "audiobook"}} {
		exec(`INSERT INTO libraries (id, name, kind, root_path, created_at, updated_at) VALUES (?, ?, ?, ?, 0, 0)`, l.id, l.name, l.kind, filepath.Join(dir, l.name))
	}
	item := func(id, lib int, kind string, parent any, title string, season, ep any) {
		exec(`INSERT INTO items (id, library_id, kind, parent_id, group_key, title, sort_title, year, season_number, episode_number, added_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 2001, ?, ?, 0, 0)`, id, lib, kind, parent, fmt.Sprint(id), title, title, season, ep)
	}
	version := func(id, item, lib int, p string) {
		exec(`INSERT INTO media_versions (id, item_id, library_id, path, rel_path, size, mtime, container, duration_ms, width, height, bitrate, added_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 256, 0, 'mkv', 3723004, 1280, 720, 8000000, 0, 0)`, id, item, lib, p, filepath.Base(p))
	}
	item(movieItem, libMovies, "movie", nil, "Harbor Lights", nil, nil)
	version(movieVersion, movieItem, libMovies, file("Movies", "Harbor Lights (2001)/Harbor Lights (2001).mkv"))
	version(movieVersion2, movieItem, libMovies, file("Movies", "Harbor Lights (2001)/Harbor Lights (2001) - 480p.mp4"))
	exec(`INSERT INTO artwork (item_id, kind, source, source_path, updated_at) VALUES (?, 'poster', 'local', 'x', 0)`, movieItem)
	item(privateItem, libPrivate, "movie", nil, "Secret Film", nil, nil)
	version(privateVer, privateItem, libPrivate, file("Private", "Secret Film/Secret Film.mp4"))
	exec(`INSERT INTO artwork (item_id, kind, source, source_path, updated_at) VALUES (?, 'poster', 'local', 'x', 0)`, privateItem)
	item(showItem, libTV, "show", nil, "Quiet Street", nil, nil)
	exec(`INSERT INTO artwork (item_id, kind, source, source_path, updated_at) VALUES (?, 'poster', 'local', 'x', 0)`, showItem)
	item(seasonItem, libTV, "season", showItem, "Season 1", 1, nil)
	item(episode1, libTV, "episode", seasonItem, "Pilot", 1, 1)
	item(episode2, libTV, "episode", seasonItem, "Second", 1, 2)
	version(ep1Version, episode1, libTV, file("TV", "Quiet Street/Season 01/S01E01.mkv"))
	version(ep2Version, episode2, libTV, file("TV", "Quiet Street/Season 01/S01E02.mkv"))
	exec(`INSERT INTO music_artists (id, library_id, group_key, name, sort_name, added_at, updated_at) VALUES (?, ?, 'gh', 'Glass Harbor', 'Glass Harbor', 0, 0)`, artistID, libMusic)
	exec(`INSERT INTO music_albums (id, library_id, artist_id, group_key, title, sort_title, year, folder, cover_path, added_at, updated_at)
		VALUES (?, ?, ?, 'sf', 'Signal Fires', 'Signal Fires', 2019, 'Glass Harbor/Signal Fires', 'Glass Harbor/Signal Fires/cover.jpg', 0, 0)`, albumID, libMusic, artistID)
	for i, tr := range []int{track1, track2} {
		p := file("Music", fmt.Sprintf("Glass Harbor/Signal Fires/0%d.flac", i+1))
		exec(`INSERT INTO music_tracks (id, library_id, album_id, artist_id, path, rel_path, size, mtime, title, artist_name, track_number, duration_ms, added_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, 256, 0, ?, 'Glass Harbor', ?, 12000, 0, 0)`, tr, libMusic, albumID, artistID, p, filepath.Base(p), fmt.Sprintf("Track %d", i+1), i+1)
	}
	exec(`INSERT INTO audiobook_books (id, library_id, group_key, folder, title, sort_title, author, author_sort, added_at, updated_at)
		VALUES (?, ?, 'b', 'Tide', 'Tide Tables', 'Tide Tables', 'A. Writer', 'Writer, A.', 0, 0)`, bookID, libBooks)
	for i, bf := range []int{bookFile1, bookFile2} {
		p := file("Books", fmt.Sprintf("Tide/Part %d.m4b", i+1))
		exec(`INSERT INTO audiobook_files (id, library_id, book_id, path, rel_path, size, mtime, position, title, duration_ms, added_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 256, 0, ?, ?, 60000, 0, 0)`, bf, libBooks, bookID, p, filepath.Base(p), i, fmt.Sprintf("Part %d", i+1))
	}

	exec(`INSERT INTO music_artists (id, library_id, group_key, name, sort_name, added_at, updated_at) VALUES (?, ?, 'pa', 'Hidden Band', 'Hidden Band', 0, 0)`, privArtist, libPrivMusic)
	exec(`INSERT INTO music_albums (id, library_id, artist_id, group_key, title, sort_title, year, folder, cover_path, added_at, updated_at)
		VALUES (?, ?, ?, 'hb', 'Hidden Album', 'Hidden Album', 2020, 'Hidden Band/Hidden Album', 'Hidden Band/Hidden Album/cover.jpg', 0, 0)`, privAlbum, libPrivMusic, privArtist)
	pt := file("Private Music", "Hidden Band/Hidden Album/01.flac")
	exec(`INSERT INTO music_tracks (id, library_id, album_id, artist_id, path, rel_path, size, mtime, title, artist_name, track_number, duration_ms, added_at, updated_at)
		VALUES (?, ?, ?, ?, ?, '01.flac', 256, 0, 'Hidden Track', 'Hidden Band', 1, 12000, 0, 0)`, privTrack, libPrivMusic, privAlbum, privArtist, pt)
	exec(`INSERT INTO audiobook_books (id, library_id, group_key, folder, title, sort_title, author, author_sort, cover_path, added_at, updated_at)
		VALUES (?, ?, 'hb', 'Hidden', 'Hidden Book', 'Hidden Book', 'B. Writer', 'Writer, B.', 'Hidden/cover.jpg', 0, 0)`, privBook, libPrivBooks)
	pb := file("Private Books", "Hidden/Part 1.m4b")
	exec(`INSERT INTO audiobook_files (id, library_id, book_id, path, rel_path, size, mtime, position, title, duration_ms, added_at, updated_at)
		VALUES (?, ?, ?, ?, 'Part 1.m4b', 256, 0, 0, 'Hidden Part', 60000, 0, 0)`, privBookFile, libPrivBooks, privBook, pb)
	// The shared book has a cover too, as a control for the hidden one.
	exec(`UPDATE audiobook_books SET cover_path = 'Tide/cover.jpg' WHERE id = ?`, bookID)

	f.s = New(Options{DB: conn, Log: discard(), ServerName: "Den <VCRX> & Co", Version: "test", DefaultPort: 0, MainPort: 3750, Art: fakeArt{dir}})
	f.s.ssdpListen = "127.0.0.1:0"
	f.s.joinGroup = false
	f.s.replyDelay = func(int) time.Duration { return 0 }
	// Browse and stream tests talk to the handler directly, as a client on
	// 192.168.1.0/24; tests that bind real sockets use loopback instead.
	f.s.pick = func() ([]Iface, error) {
		return []Iface{{Name: "lo", Addr: netip.MustParseAddr("127.0.0.1"), Prefix: netip.MustParsePrefix("127.0.0.0/8")}}, nil
	}
	ifaces := []Iface{{Name: "eth0", Addr: netip.MustParseAddr("192.168.1.10"), Prefix: f.lan}}
	f.s.ifaces.Store(&ifaces)
	f.s.on.Store(true)
	var err2 error
	if _, f.s.uuid, err2 = load(context.Background(), conn); err2 != nil {
		t.Fatal(err2)
	}
	f.share(libMovies, libTV, libMusic, libBooks)
	return f
}

// share ticks exactly these libraries, straight in the database.
func (f *fixture) share(ids ...int) {
	f.t.Helper()
	if _, err := f.db.Exec(`DELETE FROM dlna_libraries`); err != nil {
		f.t.Fatal(err)
	}
	for _, id := range ids {
		if _, err := f.db.Exec(`INSERT INTO dlna_libraries (library_id, shared_at) VALUES (?, 0)`, id); err != nil {
			f.t.Fatal(err)
		}
	}
}

type fakeArt struct{ dir string }

func (a fakeArt) poster() (string, error) {
	p := filepath.Join(a.dir, "art.jpg")
	return p, os.WriteFile(p, []byte("\xff\xd8\xff\xe0jpeg"), 0o644)
}
func (a fakeArt) ItemPoster(context.Context, int64) (string, error) { return a.poster() }
func (a fakeArt) AlbumCover(context.Context, int64) (string, error) { return a.poster() }
func (a fakeArt) BookCover(context.Context, int64) (string, error)  { return a.poster() }

// do sends one request to the DLNA handler from addr.
func (f *fixture) do(method, target, from string, body string, hdr map[string]string) *httptest.ResponseRecorder {
	f.t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "http://192.168.1.10:3751"+target, r)
	req.RemoteAddr = from
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	f.s.handler.ServeHTTP(w, req)
	return w
}

func browseBody(objectID, flag string, start, count int) string {
	return fmt.Sprintf(`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>`+
		`<u:Browse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1"><ObjectID>%s</ObjectID><BrowseFlag>%s</BrowseFlag>`+
		`<Filter>*</Filter><StartingIndex>%d</StartingIndex><RequestedCount>%d</RequestedCount><SortCriteria></SortCriteria></u:Browse></s:Body></s:Envelope>`,
		objectID, flag, start, count)
}

var browseAction = map[string]string{"SOAPACTION": `"urn:schemas-upnp-org:service:ContentDirectory:1#Browse"`, "Content-Type": `text/xml; charset="utf-8"`}

// browseResult is a parsed Browse reply.
type browseResult struct {
	status         int
	fault          int
	returned, tota int
	containers     []didlObj
	items          []didlObj
}

type didlObj struct {
	ID     string `xml:"id,attr"`
	Parent string `xml:"parentID,attr"`
	Count  int    `xml:"childCount,attr"`
	Title  string `xml:"title"`
	Class  string `xml:"class"`
	ArtURI string `xml:"albumArtURI"`
	Res    []struct {
		ProtocolInfo string `xml:"protocolInfo,attr"`
		Size         int64  `xml:"size,attr"`
		Duration     string `xml:"duration,attr"`
		Resolution   string `xml:"resolution,attr"`
		URL          string `xml:",chardata"`
	} `xml:"res"`
}

func (f *fixture) browse(objectID, flag string, start, count int) browseResult {
	f.t.Helper()
	w := f.do("POST", "/dlna/control/cds", f.home, browseBody(objectID, flag, start, count), browseAction)
	return parseBrowse(f.t, w)
}

func parseBrowse(t *testing.T, w *httptest.ResponseRecorder) browseResult {
	t.Helper()
	out := browseResult{status: w.Code}
	var env struct {
		Body struct {
			Resp struct {
				Result   string `xml:"Result"`
				Returned int    `xml:"NumberReturned"`
				Total    int    `xml:"TotalMatches"`
			} `xml:"BrowseResponse"`
			Fault struct {
				Detail struct {
					Err struct {
						Code int `xml:"errorCode"`
					} `xml:"UPnPError"`
				} `xml:"detail"`
			} `xml:"Fault"`
		} `xml:"Body"`
	}
	if err := xml.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("reply is not XML: %v\n%s", err, w.Body.String())
	}
	out.fault = env.Body.Fault.Detail.Err.Code
	out.returned, out.tota = env.Body.Resp.Returned, env.Body.Resp.Total
	if env.Body.Resp.Result != "" {
		var d struct {
			Containers []didlObj `xml:"container"`
			Items      []didlObj `xml:"item"`
		}
		if err := xml.Unmarshal([]byte(env.Body.Resp.Result), &d); err != nil {
			t.Fatalf("Result is not DIDL-Lite: %v\n%s", err, env.Body.Resp.Result)
		}
		out.containers, out.items = d.Containers, d.Items
	}
	return out
}

func ids(objs []didlObj) []string {
	out := make([]string, len(objs))
	for i, o := range objs {
		out[i] = o.ID
	}
	return out
}

// freePort is a loopback TCP port nothing listens on right now.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return p
}

// get fetches a URL on a real DLNA listener.
func get(t *testing.T, url string) (*http.Response, error) {
	t.Helper()
	c := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	return c.Get(url)
}
