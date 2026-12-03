package dlna

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ObjectIDs are a kind letter and a database id, or "0" for the root:
//
//	l library   i movie, show, season or episode   a music artist
//	b album     t music track   k audiobook   f audiobook file
//
// They are parsed strictly and only ever become a query parameter, so no
// ObjectID can name a path.
func parseObjectID(s string) (kind byte, id int64, ok bool) {
	if len(s) < 2 || len(s) > 20 || !strings.ContainsRune("liabtkfv", rune(s[0])) || s[1] == '0' {
		return 0, 0, false
	}
	for _, c := range s[1:] {
		if c < '0' || c > '9' {
			return 0, 0, false
		}
	}
	n, err := strconv.ParseInt(s[1:], 10, 64)
	if err != nil || n <= 0 {
		return 0, 0, false
	}
	return s[0], n, true
}

func oid(kind byte, id int64) string { return string(kind) + strconv.FormatInt(id, 10) }

// maxPage caps one Browse reply; RequestedCount 0 (everything) gets this
// many, and TotalMatches tells the client to ask for the rest.
const maxPage = 1000

type resource struct {
	media      string // media id with extension, e.g. v12.mkv
	mime       string
	size       int64
	durationMs int64
	width      int64
	height     int64
	bitrate    int64 // bits per second
	sampleRate int64
	channels   int64
}

type object struct {
	id, parent string
	container  bool
	childCount int
	title      string
	class      string
	art        string // art id, e.g. i12
	creator    string
	artist     string
	album      string
	genre      string
	date       string
	track      int64
	res        []resource
	videoItem  int64  // the item whose versions are this object's res
	libKind    string // for a library: its kind, for its child count
}

type browser struct {
	db   *sql.DB
	base string
	art  bool
}

// listing is one kind of object: its columns and joins, and how a row
// becomes an object. Every from clause joins dlna_libraries, so nothing from
// a library that is not shared can be listed or found.
type listing struct {
	cols, from string
	scan       func(scanner) (object, error)
}

type scanner interface{ Scan(dest ...any) error }

const hasVersion = `EXISTS (SELECT 1 FROM media_versions v WHERE v.item_id = i.id AND v.missing_since IS NULL)`

var (
	libraryList = listing{
		cols: `SELECT l.id, l.name, l.kind`,
		from: ` FROM libraries l JOIN dlna_libraries d ON d.library_id = l.id`,
		scan: func(r scanner) (object, error) {
			var o object
			var id int64
			var kind string
			err := r.Scan(&id, &o.title, &kind)
			// childCount is filled in by fill, per kind.
			o.id, o.parent, o.container, o.class, o.libKind = oid('l', id), "0", true, "object.container.storageFolder", kind
			return o, err
		},
	}
	itemList = listing{
		cols: `SELECT i.id, i.kind, i.parent_id, i.library_id, i.title, i.year, i.episode_number,
			(SELECT a.item_id FROM artwork a WHERE a.kind = 'poster' AND a.item_id IN (i.id, i.parent_id, p.parent_id)
				ORDER BY CASE a.item_id WHEN i.id THEN 0 WHEN i.parent_id THEN 1 ELSE 2 END LIMIT 1),
			CASE i.kind
				WHEN 'show' THEN (SELECT COUNT(*) FROM items s WHERE s.parent_id = i.id AND s.kind = 'season' AND s.missing_since IS NULL)
				WHEN 'season' THEN (SELECT COUNT(*) FROM items e WHERE e.parent_id = i.id AND e.kind = 'episode' AND e.missing_since IS NULL
					AND EXISTS (SELECT 1 FROM media_versions v WHERE v.item_id = e.id AND v.missing_since IS NULL))
				ELSE 0 END`,
		from: ` FROM items i LEFT JOIN items p ON p.id = i.parent_id JOIN dlna_libraries d ON d.library_id = i.library_id`,
		scan: func(r scanner) (object, error) {
			var o object
			var id, lib int64
			var kind string
			var parent, year, ep, art sql.NullInt64
			if err := r.Scan(&id, &kind, &parent, &lib, &o.title, &year, &ep, &art, &o.childCount); err != nil {
				return o, err
			}
			o.id = oid('i', id)
			if parent.Valid {
				o.parent = oid('i', parent.Int64)
			} else {
				o.parent = oid('l', lib)
			}
			if art.Valid {
				o.art = oid('i', art.Int64)
			}
			if year.Valid && year.Int64 > 0 {
				o.date = fmt.Sprintf("%04d-01-01", year.Int64)
			}
			switch kind {
			case "show", "season":
				o.container, o.class = true, "object.container.storageFolder"
			case "movie":
				o.class, o.videoItem = "object.item.videoItem.movie", id
			default:
				o.class, o.videoItem = "object.item.videoItem", id
				if ep.Valid {
					o.title = fmt.Sprintf("%d. %s", ep.Int64, o.title)
				}
			}
			return o, nil
		},
	}
	artistList = listing{
		cols: `SELECT ar.id, ar.library_id, ar.name, (SELECT COUNT(*) FROM music_albums a WHERE a.artist_id = ar.id AND a.missing_since IS NULL
			AND EXISTS (SELECT 1 FROM music_tracks t WHERE t.album_id = a.id AND t.missing_since IS NULL))`,
		from: ` FROM music_artists ar JOIN dlna_libraries d ON d.library_id = ar.library_id`,
		scan: func(r scanner) (object, error) {
			var o object
			var id, lib int64
			err := r.Scan(&id, &lib, &o.title, &o.childCount)
			o.id, o.parent, o.container, o.class = oid('a', id), oid('l', lib), true, "object.container.person.musicArtist"
			return o, err
		},
	}
	albumList = listing{
		cols: `SELECT a.id, a.artist_id, a.title, a.year, COALESCE(a.genre, ''), a.cover_path IS NOT NULL, ar.name,
			(SELECT COUNT(*) FROM music_tracks t WHERE t.album_id = a.id AND t.missing_since IS NULL)`,
		from: ` FROM music_albums a JOIN music_artists ar ON ar.id = a.artist_id JOIN dlna_libraries d ON d.library_id = a.library_id`,
		scan: func(r scanner) (object, error) {
			var o object
			var id, artist int64
			var year sql.NullInt64
			var cover bool
			if err := r.Scan(&id, &artist, &o.title, &year, &o.genre, &cover, &o.artist, &o.childCount); err != nil {
				return o, err
			}
			o.id, o.parent, o.container, o.class = oid('b', id), oid('a', artist), true, "object.container.album.musicAlbum"
			if cover {
				o.art = oid('b', id)
			}
			if year.Valid && year.Int64 > 0 {
				o.date = fmt.Sprintf("%04d-01-01", year.Int64)
			}
			return o, nil
		},
	}
	trackList = listing{
		cols: `SELECT t.id, t.album_id, t.title, t.artist_name, t.track_number, t.duration_ms, t.size, t.path, t.bitrate, t.sample_rate,
			t.channels, a.title, COALESCE(a.genre, ''), a.cover_path IS NOT NULL`,
		from: ` FROM music_tracks t JOIN music_albums a ON a.id = t.album_id JOIN dlna_libraries d ON d.library_id = t.library_id`,
		scan: func(r scanner) (object, error) {
			var o object
			var id, album, size int64
			var track, dur, br, sr, ch sql.NullInt64
			var p string
			var cover bool
			if err := r.Scan(&id, &album, &o.title, &o.artist, &track, &dur, &size, &p, &br, &sr, &ch, &o.album, &o.genre, &cover); err != nil {
				return o, err
			}
			o.id, o.parent, o.class, o.creator, o.track = oid('t', id), oid('b', album), "object.item.audioItem.musicTrack", o.artist, track.Int64
			if cover {
				o.art = oid('b', album)
			}
			o.res = []resource{{media: oid('t', id) + "." + extOf(p), mime: mimeFor(p), size: size, durationMs: dur.Int64,
				bitrate: br.Int64, sampleRate: sr.Int64, channels: ch.Int64}}
			return o, nil
		},
	}
	bookList = listing{
		cols: `SELECT b.id, b.library_id, b.title, b.author, b.year, b.cover_path IS NOT NULL,
			(SELECT COUNT(*) FROM audiobook_files f WHERE f.book_id = b.id AND f.missing_since IS NULL)`,
		from: ` FROM audiobook_books b JOIN dlna_libraries d ON d.library_id = b.library_id`,
		scan: func(r scanner) (object, error) {
			var o object
			var id, lib int64
			var year sql.NullInt64
			var cover bool
			if err := r.Scan(&id, &lib, &o.title, &o.creator, &year, &cover, &o.childCount); err != nil {
				return o, err
			}
			o.id, o.parent, o.container, o.class, o.artist = oid('k', id), oid('l', lib), true, "object.container.album.musicAlbum", o.creator
			if cover {
				o.art = oid('k', id)
			}
			if year.Valid && year.Int64 > 0 {
				o.date = fmt.Sprintf("%04d-01-01", year.Int64)
			}
			return o, nil
		},
	}
	bookFileList = listing{
		cols: `SELECT f.id, f.book_id, f.title, f.duration_ms, f.size, f.path, f.bitrate, f.sample_rate, f.channels, f.position,
			b.title, b.author, b.cover_path IS NOT NULL`,
		from: ` FROM audiobook_files f JOIN audiobook_books b ON b.id = f.book_id JOIN dlna_libraries d ON d.library_id = f.library_id`,
		scan: func(r scanner) (object, error) {
			var o object
			var id, book, size, pos int64
			var dur, br, sr, ch sql.NullInt64
			var p string
			var cover bool
			if err := r.Scan(&id, &book, &o.title, &dur, &size, &p, &br, &sr, &ch, &pos, &o.album, &o.creator, &cover); err != nil {
				return o, err
			}
			o.id, o.parent, o.class, o.artist, o.track = oid('f', id), oid('k', book), "object.item.audioItem.audioBook", o.creator, pos+1
			if cover {
				o.art = oid('k', book)
			}
			o.res = []resource{{media: oid('f', id) + "." + extOf(p), mime: mimeFor(p), size: size, durationMs: dur.Int64,
				bitrate: br.Int64, sampleRate: sr.Int64, channels: ch.Int64}}
			return o, nil
		},
	}
)

// Where each kind of object is found, and in what order its siblings come.
const (
	whereItem      = `i.id = ? AND i.missing_since IS NULL AND (i.kind IN ('show', 'season') OR ` + hasVersion + `)`
	whereLibMovies = `i.library_id = ? AND i.kind = 'movie' AND i.missing_since IS NULL AND ` + hasVersion
	whereLibShows  = `i.library_id = ? AND i.kind = 'show' AND i.missing_since IS NULL`
	whereSeasons   = `i.parent_id = ? AND i.kind = 'season' AND i.missing_since IS NULL`
	whereEpisodes  = `i.parent_id = ? AND i.kind = 'episode' AND i.missing_since IS NULL AND ` + hasVersion
	orderTitles    = `i.sort_title COLLATE NOCASE, i.id`
	orderSeasons   = `i.season_number, i.sort_title COLLATE NOCASE, i.id`
	orderEpisodes  = `i.episode_number, i.sort_title COLLATE NOCASE, i.id`

	albumLive   = `a.missing_since IS NULL AND EXISTS (SELECT 1 FROM music_tracks t2 WHERE t2.album_id = a.id AND t2.missing_since IS NULL)`
	whereArtist = `ar.id = ? AND ar.missing_since IS NULL`
	whereLibArt = `ar.library_id = ? AND ar.missing_since IS NULL AND EXISTS (SELECT 1 FROM music_albums a WHERE a.artist_id = ar.id AND ` + albumLive + `)`
	whereAlbum  = `a.id = ? AND ` + albumLive
	whereAlbums = `a.artist_id = ? AND ` + albumLive
	whereTrack  = `t.id = ? AND t.missing_since IS NULL AND a.missing_since IS NULL`
	whereTracks = `t.album_id = ? AND t.missing_since IS NULL`
	orderTracks = `COALESCE(t.disc_number, 0), COALESCE(t.track_number, 0), t.title COLLATE NOCASE, t.id`
	whereBook   = `b.id = ? AND b.missing_since IS NULL`
	whereBooks  = `b.library_id = ? AND b.missing_since IS NULL`
	whereFile   = `f.id = ? AND f.missing_since IS NULL AND b.missing_since IS NULL`
	whereFiles  = `f.book_id = ? AND f.missing_since IS NULL`
)

func (b browser) one(ctx context.Context, l listing, where string, arg any) (object, error) {
	o, err := l.scan(b.db.QueryRowContext(ctx, l.cols+l.from+" WHERE "+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return o, errNoSuchObject
	}
	if err != nil {
		return o, err
	}
	return b.fill(ctx, []object{o})[0], nil
}

func (b browser) page(ctx context.Context, l listing, where, order string, args []any, start, count int) ([]object, int, error) {
	var total int
	if err := b.db.QueryRowContext(ctx, "SELECT COUNT(*)"+l.from+" WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if start >= total {
		return []object{}, total, nil
	}
	rows, err := b.db.QueryContext(ctx, l.cols+l.from+" WHERE "+where+" ORDER BY "+order+" LIMIT ? OFFSET ?", append(args, count, start)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []object{}
	for rows.Next() {
		o, err := l.scan(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return b.fill(ctx, out), total, nil
}

// fill adds what a row alone cannot say: a library's child count, and each
// video item's files (one res per version).
func (b browser) fill(ctx context.Context, objs []object) []object {
	var ids []any
	at := map[int64]int{}
	for i := range objs {
		o := &objs[i]
		if o.libKind != "" {
			if w, ok := topWhere[o.libKind]; ok {
				_, lib, _ := parseObjectID(o.id)
				_ = b.db.QueryRowContext(ctx, "SELECT COUNT(*)"+w.l.from+" WHERE "+w.where, lib).Scan(&o.childCount)
			}
		}
		if o.videoItem != 0 {
			at[o.videoItem] = i
			ids = append(ids, o.videoItem)
		}
	}
	if len(ids) == 0 {
		return objs
	}
	rows, err := b.db.QueryContext(ctx, `SELECT v.id, v.item_id, v.path, v.size, v.duration_ms, v.width, v.height, v.bitrate
		FROM media_versions v WHERE v.missing_since IS NULL AND v.item_id IN (?`+strings.Repeat(", ?", len(ids)-1)+`)
		ORDER BY v.item_id, v.height DESC, v.id`, ids...)
	if err != nil {
		return objs
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var vid, item, size int64
		var p string
		var dur, w, h, br sql.NullInt64
		if rows.Scan(&vid, &item, &p, &size, &dur, &w, &h, &br) != nil {
			continue
		}
		o := &objs[at[item]]
		o.res = append(o.res, resource{media: oid('v', vid) + "." + extOf(p), mime: mimeFor(p), size: size, durationMs: dur.Int64,
			width: w.Int64, height: h.Int64, bitrate: br.Int64})
	}
	_ = rows.Err() // a version list cut short still lists what it read
	return objs
}

type top struct {
	l            listing
	where, order string
}

// topWhere is what a shared library of each kind lists at its top.
var topWhere = map[string]top{
	"movie":     {itemList, whereLibMovies, orderTitles},
	"show":      {itemList, whereLibShows, orderTitles},
	"music":     {artistList, whereLibArt, `ar.sort_name COLLATE NOCASE, ar.id`},
	"audiobook": {bookList, whereBooks, `b.author_sort COLLATE NOCASE, b.sort_title COLLATE NOCASE, b.id`},
}

func rootObject() object {
	return object{id: "0", parent: "-1", container: true, title: "VCRX", class: "object.container.storageFolder"}
}

// metadata is BrowseMetadata: the object itself.
func (b browser) metadata(ctx context.Context, id string) (object, error) {
	if id == "0" {
		o := rootObject()
		err := b.db.QueryRowContext(ctx, "SELECT COUNT(*)"+libraryList.from).Scan(&o.childCount)
		return o, err
	}
	kind, n, ok := parseObjectID(id)
	if !ok {
		return object{}, errNoSuchObject
	}
	switch kind {
	case 'l':
		return b.one(ctx, libraryList, `l.id = ?`, n)
	case 'i':
		return b.one(ctx, itemList, whereItem, n)
	case 'a':
		return b.one(ctx, artistList, whereArtist, n)
	case 'b':
		return b.one(ctx, albumList, whereAlbum, n)
	case 't':
		return b.one(ctx, trackList, whereTrack, n)
	case 'k':
		return b.one(ctx, bookList, whereBook, n)
	case 'f':
		return b.one(ctx, bookFileList, whereFile, n)
	}
	return object{}, errNoSuchObject
}

// children is BrowseDirectChildren: one page of a container's children and
// how many there are in all.
func (b browser) children(ctx context.Context, id string, start, count int) ([]object, int, error) {
	if count <= 0 || count > maxPage {
		count = maxPage
	}
	if id == "0" {
		return b.page(ctx, libraryList, "1 = 1", `l.name COLLATE NOCASE, l.id`, nil, start, count)
	}
	self, err := b.metadata(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	if !self.container {
		return nil, 0, errNoContainer
	}
	kind, n, _ := parseObjectID(id)
	switch kind {
	case 'l':
		var lk string
		if err := b.db.QueryRowContext(ctx, `SELECT kind FROM libraries WHERE id = ?`, n).Scan(&lk); err != nil {
			return nil, 0, err
		}
		t, ok := topWhere[lk]
		if !ok {
			return []object{}, 0, nil
		}
		return b.page(ctx, t.l, t.where, t.order, []any{n}, start, count)
	case 'i':
		if self.class == "object.container.storageFolder" && strings.HasPrefix(self.parent, "l") {
			return b.page(ctx, itemList, whereSeasons, orderSeasons, []any{n}, start, count)
		}
		return b.page(ctx, itemList, whereEpisodes, orderEpisodes, []any{n}, start, count)
	case 'a':
		return b.page(ctx, albumList, whereAlbums, `a.year, a.sort_title COLLATE NOCASE, a.id`, []any{n}, start, count)
	case 'b':
		return b.page(ctx, trackList, whereTracks, orderTracks, []any{n}, start, count)
	case 'k':
		return b.page(ctx, bookFileList, whereFiles, `f.position, f.id`, []any{n}, start, count)
	}
	return nil, 0, errNoContainer
}

// didl renders objects as DIDL-Lite, the XML that Browse's Result carries.
func didl(base string, objs []object) string {
	var s strings.Builder
	s.WriteString(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" ` +
		`xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:dlna="urn:schemas-dlna-org:metadata-1-0/">`)
	for _, o := range objs {
		if o.container {
			s.WriteString(`<container id="` + esc(o.id) + `" parentID="` + esc(o.parent) + `" restricted="1" searchable="0" childCount="` +
				strconv.Itoa(o.childCount) + `">`)
		} else {
			s.WriteString(`<item id="` + esc(o.id) + `" parentID="` + esc(o.parent) + `" restricted="1">`)
		}
		s.WriteString("<dc:title>" + esc(o.title) + "</dc:title><upnp:class>" + o.class + "</upnp:class>")
		if o.creator != "" {
			s.WriteString("<dc:creator>" + esc(o.creator) + "</dc:creator>")
		}
		if o.artist != "" {
			s.WriteString("<upnp:artist>" + esc(o.artist) + "</upnp:artist>")
		}
		if o.album != "" {
			s.WriteString("<upnp:album>" + esc(o.album) + "</upnp:album>")
		}
		if o.genre != "" {
			s.WriteString("<upnp:genre>" + esc(o.genre) + "</upnp:genre>")
		}
		if o.track > 0 {
			s.WriteString("<upnp:originalTrackNumber>" + strconv.FormatInt(o.track, 10) + "</upnp:originalTrackNumber>")
		}
		if o.date != "" {
			s.WriteString("<dc:date>" + o.date + "</dc:date>")
		}
		if o.art != "" {
			s.WriteString("<upnp:albumArtURI>" + esc(base+"/dlna/art/"+o.art+".jpg") + "</upnp:albumArtURI>")
		}
		for _, r := range o.res {
			s.WriteString(`<res protocolInfo="` + esc(protocolInfo(r.mime)) + `" size="` + strconv.FormatInt(r.size, 10) + `"`)
			if r.durationMs > 0 {
				s.WriteString(` duration="` + duration(r.durationMs) + `"`)
			}
			if r.width > 0 && r.height > 0 {
				s.WriteString(` resolution="` + strconv.FormatInt(r.width, 10) + "x" + strconv.FormatInt(r.height, 10) + `"`)
			}
			if r.bitrate > 0 {
				s.WriteString(` bitrate="` + strconv.FormatInt(r.bitrate/8, 10) + `"`) // UPnP counts bytes per second
			}
			if r.sampleRate > 0 {
				s.WriteString(` sampleFrequency="` + strconv.FormatInt(r.sampleRate, 10) + `"`)
			}
			if r.channels > 0 {
				s.WriteString(` nrAudioChannels="` + strconv.FormatInt(r.channels, 10) + `"`)
			}
			s.WriteString(">" + esc(base+"/dlna/media/"+r.media) + "</res>")
		}
		if o.container {
			s.WriteString("</container>")
		} else {
			s.WriteString("</item>")
		}
	}
	s.WriteString("</DIDL-Lite>")
	return s.String()
}

// duration is UPnP's H+:MM:SS.mmm.
func duration(ms int64) string {
	return fmt.Sprintf("%d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}
