//go:build vcrxdev

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Development builds only (go build -tags vcrxdev, which scripts/dev-server.sh
// uses). Neither the Dockerfile nor CI's release image passes the tag, so none
// of this exists in a server anyone runs for real.

// devHomeDate pins the date Home's seasonal rows and daily rotation go by to
// VCRX_DEV_HOME_DATE (YYYY-MM-DD, local), so the web smoke test sees the
// Halloween row whatever day it runs.
func devHomeDate(log *slog.Logger) func() time.Time {
	v := os.Getenv("VCRX_DEV_HOME_DATE")
	if v == "" {
		return nil
	}
	d, err := time.ParseInLocation("2006-01-02", v, time.Local)
	if err != nil {
		log.Error("VCRX_DEV_HOME_DATE is not YYYY-MM-DD; using the real date", "value", v)
		return nil
	}
	log.Warn("development build: Home's date is pinned", "date", v)
	noon := d.Add(12 * time.Hour)
	return func() time.Time { return noon }
}

// devCommand runs "vcrx dev-seed": a play history for the sample library, so
// Home's Trending, Most Watched and Because You Watched rows have something
// to show. It writes once; a second run changes nothing. And "vcrx dev-feeds
// DIR ADDR", the sample podcast host (see devFeeds).
func devCommand(name string, args []string) (bool, error) {
	if name == "dev-feeds" {
		if len(args) != 2 {
			return true, errors.New("usage: vcrx dev-feeds DIR 127.0.0.1:PORT")
		}
		return true, devFeeds(args[0], args[1])
	}
	if name != "dev-seed" {
		return false, nil
	}
	ctx := context.Background()
	a, err := open(ctx)
	if err != nil {
		return true, err
	}
	defer func() { _ = a.db.Close() }()
	return true, devSeed(ctx, a.db, time.Now())
}

func devSeed(ctx context.Context, conn *sql.DB, now time.Time) error {
	var done int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM settings WHERE key = 'dev_seed'`).Scan(&done); err != nil || done > 0 {
		return err
	}
	var uid int64
	var uname string
	if err := conn.QueryRowContext(ctx, `SELECT id, username FROM users ORDER BY id LIMIT 1`).Scan(&uid, &uname); err != nil {
		return fmt.Errorf("dev-seed needs a user: %w", err)
	}
	find := func(title string) (int64, string, bool) {
		var id int64
		var kind string
		err := conn.QueryRowContext(ctx, `SELECT id, kind FROM items WHERE title = ? AND kind IN ('movie', 'episode') ORDER BY id LIMIT 1`, title).Scan(&id, &kind)
		return id, kind, err == nil
	}
	day := 24 * time.Hour
	plays := []struct {
		title string
		n     int
		ago   time.Duration
	}{
		{"Harbor Lights", 5, 1 * day}, {"Hollow Pines", 4, 2 * day}, {"Paper Trail", 3, 3 * day},
		{"Grave Weather", 3, 4 * day}, {"Starlight Diner", 2, 5 * day}, {"The Lantern Hour", 2, 6 * day},
		{"Copper Valley", 6, 60 * day}, {"Iron Meridian", 4, 90 * day}, {"Twin Rivers", 2, 120 * day},
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	n := 0
	for _, p := range plays {
		id, kind, ok := find(p.title)
		if !ok {
			continue
		}
		for k := range p.n {
			at := now.Add(-p.ago - time.Duration(k)*time.Hour).UnixMilli()
			if _, err := tx.ExecContext(ctx, `INSERT INTO playback_sessions (id, user_id, item_id, username, item_title, item_kind,
					decision, decision_reason, state, played_ms, duration_ms, last_position_ms, started_at, last_event_at, ended_at)
				VALUES (?, ?, ?, ?, ?, ?, 'direct_play', 'dev-seed', 'stopped', 2400000, 2400000, 2300000, ?, ?, ?)`,
				"dev-seed-"+strconv.Itoa(n), uid, id, uname, p.title, kind, at, at+2400000, at+2400000); err != nil {
				return err
			}
			n++
		}
	}
	// Finished yesterday, for Because You Watched; finished long ago, for Rediscover.
	for title, ago := range map[string]time.Duration{"Harbor Lights": day, "Paper Trail": 400 * day} {
		id, _, ok := find(title)
		if !ok {
			continue
		}
		at := now.Add(-ago).UnixMilli()
		if _, err := tx.ExecContext(ctx, `INSERT INTO watch_state (user_id, item_id, position_ms, played, play_count, last_played_at, updated_at)
			VALUES (?, ?, 0, 1, 1, ?, ?) ON CONFLICT (user_id, item_id) DO NOTHING`, uid, id, at, at); err != nil {
			return err
		}
	}
	if n == 0 {
		return errors.New("dev-seed found none of the sample titles; scan the libraries first")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES ('dev_seed', ?, ?)`, strconv.Itoa(n), now.UnixMilli()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	fmt.Printf("dev-seed: %d plays\n", n)
	return nil
}

// devFeeds serves dir on addr, a loopback address: the sample podcast feed
// scripts/dev-server.sh writes, its artwork and its episodes, so the web
// smoke test can subscribe without the internet. http.FileServer answers
// Range requests, as a real podcast host does. The dev server reaches it only
// because vcrx.yaml lists it in podcasts.allow_hosts.
func devFeeds(dir, addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("dev-feeds listens on loopback only, not %q", addr)
	}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.Dir(dir)))
	devArchive(mux, filepath.Join(dir, "lma"))
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	return srv.ListenAndServe()
}

// devArchive answers like archive.org for one invented band, The Harbor
// Band: its search, metadata and downloads, so the Live Music Archive can be
// tried and the web smoke test can play a show without the internet. Two
// recordings of one night (a soundboard marked stream_only and an audience
// tape), two tracks each, served from dir (t01.mp3, t02.mp3) with Range.
// devPNG is a 1x1 green PNG.
var devPNG = []byte("\x89PNG\x0d\x0a\x1a\x0a\x00\x00\x00\x0dIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde\x00\x00\x00\x0cIDATx\x9cc`\xf8\xef\x08\x00\x02C\x01A(d\xacx\x00\x00\x00\x00IEND\xaeB`\x82")

func devArchive(mux *http.ServeMux, dir string) {
	const band = "HarborBand"
	// other is a recording by another invented band, for the front page's
	// trending row; it opens and plays like the Harbor Band's, from the same files.
	const other = "pierquartet2001-05-05"
	shows := map[string]string{"harbor1999-07-04.sbd": "Soundboard", "harbor1999-07-04.aud": "Audience"}
	mux.HandleFunc("GET /advancedsearch.php", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		docs := []map[string]any{}
		recording := func(id string) map[string]any {
			return map[string]any{"identifier": id, "creator": "The Harbor Band", "date": "1999-07-04T00:00:00Z", "venue": "Pier Hall",
				"coverage": "Port Town, ME", "collection": []string{"etree", band}, "publicdate": "2026-11-30T12:00:00Z",
				"downloads": 1204, "week": 31}
		}
		switch {
		// The front page (lma.Home): the featured band, its recordings in every row, and the same in the whole archive's.
		case strings.Contains(q, "mediatype:collection") && strings.Contains(q, "identifier:("+band+")"):
			docs = append(docs, map[string]any{"identifier": band, "title": "The Harbor Band", "item_count": len(shows)})
		case strings.Contains(q, "collection:("+band+") AND mediatype:etree"):
			docs = append(docs, recording("harbor1999-07-04.sbd"), recording("harbor1999-07-04.aud"))
		case strings.HasPrefix(q, "collection:etree AND mediatype:etree AND NOT collection:("+band+")"):
			// The rest of the archive: another invented band.
			docs = append(docs, map[string]any{"identifier": other, "creator": "The Pier Quartet",
				"date": "2001-05-05T00:00:00Z", "collection": []string{"etree", "PierQuartet"}, "week": 12, "downloads": 300})
		case strings.Contains(q, "mediatype:collection"):
			if strings.Contains(q, "harbor") {
				docs = append(docs, map[string]any{"identifier": band, "title": "The Harbor Band", "item_count": len(shows)})
			}
		case strings.Contains(q, "collection:"+band+" ") && strings.Contains(q, "year:1999"):
			for _, id := range []string{"harbor1999-07-04.aud", "harbor1999-07-04.sbd"} {
				docs = append(docs, map[string]any{"identifier": id, "date": "1999-07-04T00:00:00Z", "venue": "Pier Hall",
					"coverage": "Port Town, ME", "source": shows[id], "avg_rating": 4.5})
			}
		case strings.Contains(q, "collection:"+band+" ") && !strings.Contains(q, "year:"):
			docs = append(docs, map[string]any{"date": "1999-07-04T00:00:00Z", "creator": "The Harbor Band"})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"numFound": len(docs), "docs": docs}})
	})
	// Thumbnails: one 1x1 PNG for the band and each recording, as archive.org's /services/img answers.
	mux.HandleFunc("GET /services/img/{id}", func(w http.ResponseWriter, r *http.Request) {
		if id := r.PathValue("id"); id != band && shows[id] == "" && id != other {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(devPNG)
	})
	mux.HandleFunc("GET /metadata/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		w.Header().Set("Content-Type", "application/json")
		source, ok := shows[id]
		if !ok && id != other {
			_, _ = w.Write([]byte("{}"))
			return
		}
		colls := []string{band, "etree"}
		if source == "Soundboard" {
			colls = append(colls, "stream_only")
		}
		meta := map[string]any{"identifier": id, "mediatype": "etree", "title": "The Harbor Band Live at Pier Hall on 1999-07-04",
			"creator": "The Harbor Band", "date": "1999-07-04", "venue": "Pier Hall", "coverage": "Port Town, ME", "source": source,
			"collection": colls}
		if id == other {
			meta = map[string]any{"identifier": id, "mediatype": "etree", "title": "The Pier Quartet Live at the Boathouse on 2001-05-05",
				"creator": "The Pier Quartet", "date": "2001-05-05", "venue": "The Boathouse", "coverage": "Port Town, ME", "source": "Audience",
				"collection": []string{"PierQuartet", "etree"}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"metadata": meta,
			"files": []map[string]any{
				{"name": "t01.mp3", "format": "VBR MP3", "title": "Harbor Lights", "track": "1", "length": "00:20"},
				{"name": "t02.mp3", "format": "VBR MP3", "title": "Low Tide", "track": "2", "length": "00:15"},
				{"name": "t01.flac", "format": "Flac", "title": "Harbor Lights", "track": "1"},
			}})
	})
	mux.HandleFunc("GET /download/{id}/{file}", func(w http.ResponseWriter, r *http.Request) {
		file := r.PathValue("file")
		if _, ok := shows[r.PathValue("id")]; (!ok && r.PathValue("id") != other) || (file != "t01.mp3" && file != "t02.mp3") {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(dir, file))
	})
}
