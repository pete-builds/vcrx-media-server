package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/pete-builds/vcrx-media-server/server/internal/lma"
	"github.com/pete-builds/vcrx-media-server/server/internal/podcasts"
)

// lmaRoutes browse and play archive.org's Live Music Archive. Like podcasts
// they answer accounts and household profiles only: each one makes the server
// call archive.org with what the caller typed or chose, and they read nothing
// from the library, so no library policy applies.
func (s *Server) lmaRoutes() []route {
	return []route{
		{"GET", "/api/v1/lma/artists", accounts, s.lmaArtists},
		{"GET", "/api/v1/lma/artists/{artist_id}", accounts, s.lmaArtist},
		{"GET", "/api/v1/lma/artists/{artist_id}/shows", accounts, s.lmaShows},
		{"GET", "/api/v1/lma/shows/{show_id}", accounts, s.lmaShow},
		{"GET", "/api/v1/lma/shows/{show_id}/tracks/{n}/stream", accounts, s.lmaStream},
		{"HEAD", "/api/v1/lma/shows/{show_id}/tracks/{n}/stream", accounts, s.lmaStream},
	}
}

func (s *Server) lmaGate(w http.ResponseWriter) bool {
	if s.LMA == nil {
		writeError(w, http.StatusNotFound, "lma_off", "The Live Music Archive is not turned on on this server.")
		return false
	}
	return true
}

// lmaError answers an archive.org failure in words a person can act on.
func (s *Server) lmaError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, context.Canceled):
	case errors.Is(err, lma.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "The Live Music Archive has no such band, show or track.")
	case podcasts.Refused(err):
		s.Log.Warn("lma: refused an archive.org address", "err", err)
		writeError(w, http.StatusBadGateway, "upstream_refused", "archive.org sent the server somewhere it will not go.")
	default:
		s.Log.Info("lma: archive.org failed", "path", r.URL.Path, "err", err)
		writeError(w, http.StatusBadGateway, "upstream_failed", "archive.org did not answer. Try again in a minute.")
	}
}

func (s *Server) lmaArtists(w http.ResponseWriter, r *http.Request) {
	if !s.lmaGate(w) {
		return
	}
	artists, err := s.LMA.Artists(r.Context(), clip(r.URL.Query().Get("q"), 200))
	if err != nil {
		s.lmaError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"artists": artists})
}

func (s *Server) lmaArtist(w http.ResponseWriter, r *http.Request) {
	if !s.lmaGate(w) {
		return
	}
	y, err := s.LMA.Years(r.Context(), r.PathValue("artist_id"))
	if err != nil {
		s.lmaError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, y)
}

func (s *Server) lmaShows(w http.ResponseWriter, r *http.Request) {
	if !s.lmaGate(w) {
		return
	}
	year, err := strconv.Atoi(r.URL.Query().Get("year"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Say which year: ?year=1977.")
		return
	}
	shows, err := s.LMA.Shows(r.Context(), r.PathValue("artist_id"), year)
	if err != nil {
		s.lmaError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shows": shows})
}

type lmaTrackJSON struct {
	lma.Track
	StreamURL string `json:"stream_url"`
}

func (s *Server) lmaShow(w http.ResponseWriter, r *http.Request) {
	if !s.lmaGate(w) {
		return
	}
	show, err := s.LMA.Show(r.Context(), r.PathValue("show_id"))
	if err != nil {
		s.lmaError(w, r, err)
		return
	}
	tracks := make([]lmaTrackJSON, len(show.Tracks))
	for i, t := range show.Tracks {
		tracks[i] = lmaTrackJSON{Track: t, StreamURL: fmt.Sprintf("/api/v1/lma/shows/%s/tracks/%d/stream", show.ID, t.N)}
	}
	writeJSON(w, http.StatusOK, struct {
		lma.Show
		Tracks []lmaTrackJSON `json:"tracks"`
	}{show, tracks})
}

// lmaStream plays a track through the server, as podcasts do: archive.org's
// answer passed on as it arrives, Range and all, so seeking works and the web
// app's audio stays same-origin. Only ever audio goes out, sandboxed.
func (s *Server) lmaStream(w http.ResponseWriter, r *http.Request) {
	if !s.lmaGate(w) {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		s.lmaError(w, r, lma.ErrNotFound)
		return
	}
	resp, err := s.LMA.OpenTrack(r.Context(), r.PathValue("show_id"), n, r.Method, r.Header.Get("Range"))
	if err != nil {
		s.lmaError(w, r, err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent, http.StatusRequestedRangeNotSatisfiable:
	default:
		s.Log.Info("lma: archive.org answered an error for a track", "path", r.URL.Path, "status", resp.StatusCode)
		writeError(w, http.StatusBadGateway, "upstream_failed", "archive.org answered "+strconv.Itoa(resp.StatusCode)+" for this track.")
		return
	}
	h := w.Header()
	for _, k := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
		if v := resp.Header.Get(k); v != "" {
			h.Set(k, v)
		}
	}
	h.Set("Content-Type", streamType(resp.Header.Get("Content-Type"), "audio/mpeg"))
	h.Set("Cache-Control", "private, no-transform")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, resp.Body)
}
