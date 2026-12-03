package dlna

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pete-builds/vcrx-media-server/server/internal/fsafe"
	"github.com/pete-builds/vcrx-media-server/server/web"
)

func (s *Service) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+descPath, s.deviceXML)
	mux.HandleFunc("GET /dlna/scpd/{svc}", s.scpd)
	mux.HandleFunc("POST /dlna/control/{svc}", s.control)
	mux.HandleFunc("SUBSCRIBE /dlna/event/{svc}", s.subscribe)
	mux.HandleFunc("UNSUBSCRIBE /dlna/event/{svc}", s.unsubscribe)
	// GET patterns also match HEAD, which TVs send before playing.
	mux.HandleFunc("GET /dlna/media/{id}", s.media)
	mux.HandleFunc("GET /dlna/art/{id}", s.art)
	mux.HandleFunc("GET /dlna/icon/{name}", s.icon)
	mux.HandleFunc("/", http.NotFound)
	return s.guard(mux)
}

// guard is every DLNA request's gate: DLNA on, the client inside a chosen
// home subnet (never loopback or Tailscale), and a Host that is an IP
// address, which is what every DLNA client sends (the LOCATION URL). A name
// in Host would be a browser that a web page pointed here (DNS rebinding).
func (s *Service) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ap, err := netip.ParseAddrPort(r.RemoteAddr)
		var ifaces []Iface
		if p := s.ifaces.Load(); p != nil {
			ifaces = *p
		}
		if !s.on.Load() || err != nil || !clientAllowed(ifaces, ap.Addr(), s.allowLoopback) {
			w.Header().Set("Connection", "close")
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if _, err := netip.ParseAddr(host); err != nil {
			http.Error(w, "Bad Host", http.StatusBadRequest)
			return
		}
		w.Header().Set("Server", s.serverHeader())
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// baseURL is http://<the address the client reached>:<port>, so every URL in
// a reply works from where the client stands.
func baseURL(r *http.Request) string {
	if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		if ap, err := netip.ParseAddrPort(a.String()); err == nil {
			return "http://" + ap.String()
		}
	}
	return "http://" + r.Host
}

func writeXML(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func (s *Service) deviceXML(w http.ResponseWriter, r *http.Request) {
	writeXML(w, http.StatusOK, deviceDescription(s.opt.ServerName, s.opt.Version, s.uuid))
}

func (s *Service) scpd(w http.ResponseWriter, r *http.Request) {
	doc, ok := scpdDocs[r.PathValue("svc")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	writeXML(w, http.StatusOK, doc)
}

// icon serves the VCRX icon from the web app's own files.
func (s *Service) icon(w http.ResponseWriter, r *http.Request) {
	name := map[string]string{"64.png": "static/img/icon-64.png", "192.png": "static/img/icon-192.png"}[r.PathValue("name")]
	if name == "" {
		http.NotFound(w, r)
		return
	}
	b, err := fs.ReadFile(web.Static, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(b)
}

// mediaID parses /dlna/media/{id}: a kind letter (v a video version, t a
// music track, f an audiobook file), a positive number, and an optional
// extension that only helps clients guess the type. Anything else is refused.
func mediaID(raw string) (kind byte, id int64, ok bool) {
	base := raw
	if i := strings.IndexByte(raw, '.'); i >= 0 {
		base = raw[:i]
		ext := raw[i+1:]
		if ext == "" || len(ext) > 5 || strings.Trim(ext, "abcdefghijklmnopqrstuvwxyz0123456789") != "" {
			return 0, 0, false
		}
	}
	k, n, ok := parseObjectID(base)
	if !ok || (k != 'v' && k != 't' && k != 'f') {
		return 0, 0, false
	}
	return k, n, true
}

// media streams the original file by its id, with Range for seeking. The
// file's library must be shared right now.
func (s *Service) media(w http.ResponseWriter, r *http.Request) {
	kind, id, ok := mediaID(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	var q string
	switch kind {
	case 'v':
		q = `SELECT v.path, l.root_path FROM media_versions v JOIN items i ON i.id = v.item_id JOIN libraries l ON l.id = v.library_id
			JOIN dlna_libraries d ON d.library_id = v.library_id
			WHERE v.id = ? AND v.missing_since IS NULL AND i.missing_since IS NULL AND l.kind IN ('movie', 'show')`
	case 't':
		q = `SELECT t.path, l.root_path FROM music_tracks t JOIN libraries l ON l.id = t.library_id
			JOIN dlna_libraries d ON d.library_id = t.library_id
			WHERE t.id = ? AND t.missing_since IS NULL AND l.kind = 'music'`
	case 'f':
		q = `SELECT f.path, l.root_path FROM audiobook_files f JOIN libraries l ON l.id = f.library_id
			JOIN dlna_libraries d ON d.library_id = f.library_id
			WHERE f.id = ? AND f.missing_since IS NULL AND l.kind = 'audiobook'`
	}
	var p, root string
	err := s.opt.DB.QueryRowContext(r.Context(), q, id).Scan(&p, &root)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.opt.Log.Error("DLNA: media lookup", "err", err)
		http.Error(w, "Server error", http.StatusInternalServerError)
		return
	}
	f, fi, err := fsafe.OpenUnder(root, p)
	if err != nil {
		if errors.Is(err, fsafe.ErrOutsideRoot) {
			s.opt.Log.Error("DLNA: refused a file outside its library root", "path", p, "root", root)
		}
		http.NotFound(w, r)
		return
	}
	defer func() { _ = f.Close() }()
	mime := mimeFor(p)
	w.Header().Set("Content-Type", mime)
	setRaw(w.Header(), "transferMode.dlna.org", "Streaming")
	setRaw(w.Header(), "contentFeatures.dlna.org", contentFeatures)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// art serves a poster or cover for something a shared library holds.
func (s *Service) art(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSuffix(r.PathValue("id"), ".jpg")
	kind, id, ok := parseObjectID(raw)
	if !ok || s.opt.Art == nil {
		http.NotFound(w, r)
		return
	}
	var q string
	switch kind {
	case 'i':
		q = `SELECT 1 FROM items i JOIN dlna_libraries d ON d.library_id = i.library_id WHERE i.id = ? AND i.missing_since IS NULL`
	case 'b':
		q = `SELECT 1 FROM music_albums a JOIN dlna_libraries d ON d.library_id = a.library_id WHERE a.id = ? AND a.missing_since IS NULL`
	case 'k':
		q = `SELECT 1 FROM audiobook_books b JOIN dlna_libraries d ON d.library_id = b.library_id WHERE b.id = ? AND b.missing_since IS NULL`
	default:
		http.NotFound(w, r)
		return
	}
	var one int
	if err := s.opt.DB.QueryRowContext(r.Context(), q, id).Scan(&one); err != nil {
		http.NotFound(w, r)
		return
	}
	var p string
	var err error
	switch kind {
	case 'i':
		p, err = s.opt.Art.ItemPoster(r.Context(), id)
	case 'b':
		p, err = s.opt.Art.AlbumCover(r.Context(), id)
	case 'k':
		p, err = s.opt.Art.BookCover(r.Context(), id)
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	setRaw(w.Header(), "contentFeatures.dlna.org", "DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=00f00000000000000000000000000000")
	setRaw(w.Header(), "transferMode.dlna.org", "Interactive")
	// p is a cache file the artwork services named from a hash, never from the request.
	http.ServeFile(w, r, p) //nolint:gosec // see above
}

// setRaw sets a header with its name exactly as UPnP and DLNA spell it. Go
// would write contentFeatures.dlna.org as Contentfeatures.dlna.org, and some
// TVs match these names case by case.
func setRaw(h http.Header, k, v string) { h[k] = []string{v} }

// contentFeatures: seekable by byte range (OP=01), the original file (CI=0),
// streaming transfer, DLNA 1.5.
const contentFeatures = "DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01700000000000000000000000000000"

var mimeTypes = map[string]string{
	"mkv": "video/x-matroska", "mp4": "video/mp4", "m4v": "video/mp4", "mov": "video/quicktime", "avi": "video/x-msvideo",
	"ts": "video/mp2t", "m2ts": "video/mp2t", "mts": "video/mp2t", "webm": "video/webm", "wmv": "video/x-ms-wmv",
	"mpg": "video/mpeg", "mpeg": "video/mpeg", "flv": "video/x-flv", "ogv": "video/ogg", "3gp": "video/3gpp",
	"mp3": "audio/mpeg", "flac": "audio/x-flac", "m4a": "audio/mp4", "m4b": "audio/mp4", "aac": "audio/aac",
	"ogg": "audio/ogg", "oga": "audio/ogg", "opus": "audio/ogg", "wav": "audio/wav", "wma": "audio/x-ms-wma",
	"aif": "audio/aiff", "aiff": "audio/aiff", "ape": "audio/x-ape", "wv": "audio/x-wavpack", "alac": "audio/mp4",
}

func extOf(p string) string {
	e := strings.ToLower(strings.TrimPrefix(filepath.Ext(p), "."))
	if e == "" || len(e) > 5 || strings.Trim(e, "abcdefghijklmnopqrstuvwxyz0123456789") != "" {
		return "bin"
	}
	return e
}

func mimeFor(p string) string {
	if m, ok := mimeTypes[extOf(p)]; ok {
		return m
	}
	return "application/octet-stream"
}

func protocolInfo(mime string) string {
	return "http-get:*:" + mime + ":" + contentFeatures
}

// sourceProtocolInfo is ConnectionManager's answer to GetProtocolInfo.
func sourceProtocolInfo() string {
	seen := map[string]bool{}
	var out []string
	for _, e := range []string{"mkv", "mp4", "mov", "avi", "ts", "webm", "wmv", "mpg", "flv", "ogv", "3gp",
		"mp3", "flac", "m4a", "aac", "ogg", "wav", "wma", "aiff", "ape", "wv"} {
		m := mimeTypes[e]
		if !seen[m] {
			seen[m] = true
			out = append(out, protocolInfo(m))
		}
	}
	return strings.Join(out, ",")
}

// subscriptions accepts UPnP event subscriptions so clients that insist on
// one are content. Events are never sent: they would be outbound TCP
// connections to the client, which this server does not make. At most
// maxSubs are kept; past that the least recently renewed is dropped.
type subscriptions struct {
	mu sync.Mutex
	m  map[string]time.Time
}

const (
	subTimeout = 1800 * time.Second
	maxSubs    = 256
)

func (s *Service) subscribe(w http.ResponseWriter, r *http.Request) {
	if _, ok := scpdDocs[r.PathValue("svc")]; !ok {
		http.NotFound(w, r)
		return
	}
	sid := r.Header.Get("SID")
	cb, nt := r.Header.Get("CALLBACK"), r.Header.Get("NT")
	now := time.Now()
	s.subs.mu.Lock()
	defer s.subs.mu.Unlock()
	for k, exp := range s.subs.m {
		if now.After(exp) {
			delete(s.subs.m, k)
		}
	}
	switch {
	case sid != "" && (cb != "" || nt != ""):
		http.Error(w, "Incompatible header fields", http.StatusBadRequest)
		return
	case sid != "":
		if _, ok := s.subs.m[sid]; !ok {
			http.Error(w, "Precondition Failed", http.StatusPreconditionFailed)
			return
		}
	default:
		if nt != "upnp:event" || !strings.HasPrefix(cb, "<http://") || !strings.HasSuffix(cb, ">") {
			http.Error(w, "Precondition Failed", http.StatusPreconditionFailed)
			return
		}
		if len(s.subs.m) >= maxSubs {
			// Expired ones are already gone; make room by dropping the one
			// renewed longest ago, so no client can lock the rest out.
			oldest, at := "", time.Time{}
			for k, exp := range s.subs.m {
				if oldest == "" || exp.Before(at) {
					oldest, at = k, exp
				}
			}
			delete(s.subs.m, oldest)
		}
		var b [16]byte
		_, _ = rand.Read(b[:])
		sid = fmt.Sprintf("uuid:%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
	}
	s.subs.m[sid] = now.Add(subTimeout)
	setRaw(w.Header(), "SID", sid)
	setRaw(w.Header(), "TIMEOUT", "Second-"+strconv.Itoa(int(subTimeout/time.Second)))
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(http.StatusOK)
}

func (s *Service) unsubscribe(w http.ResponseWriter, r *http.Request) {
	sid := r.Header.Get("SID")
	s.subs.mu.Lock()
	defer s.subs.mu.Unlock()
	if _, ok := s.subs.m[sid]; !ok || sid == "" {
		http.Error(w, "Precondition Failed", http.StatusPreconditionFailed)
		return
	}
	delete(s.subs.m, sid)
	w.WriteHeader(http.StatusOK)
}
