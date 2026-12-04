package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/pete-builds/vcrx-media-server/server/internal/live"
)

// Live is IPTV (milestone 11): the channels from the admin's playlists.
// Nil lists no channels, as if no playlist were set up.
type Live struct {
	Store     *live.Store
	Refresher *live.Refresher
	// LogoDir holds the channel logos the refresher fetched.
	LogoDir string
	// Streams pulls channels for watching; nil turns watching off.
	Streams *live.Streams
}

// liveRoutes are IPTV's routes. A viewer's routes list and show only what
// policy.CanWatchLive allows; stream and playlist URLs are never sent.
func (s *Server) liveRoutes() []route {
	return []route{
		{"GET", "/api/v1/live/channels", signedIn, s.liveChannels},
		{"GET", "/api/v1/live/channels/{channel_id}/logo", signedIn, s.liveLogo},
		{"GET", "/api/v1/live/guide", signedIn, s.liveGuide},
		{"POST", "/api/v1/live/channels/{channel_id}/watch", signedIn, s.liveWatch},
		{"GET", "/api/v1/live/channels/{channel_id}/hls/{run}/index.m3u8", signedIn, s.liveWatchPlaylist},
		{"GET", "/api/v1/live/channels/{channel_id}/hls/{run}/stream.mp4", signedIn, s.liveWatchStream},
		{"GET", "/api/v1/live/channels/{channel_id}/hls/{run}/{segment}", signedIn, s.liveWatchSegment},
		{"POST", "/api/v1/live/channels/{channel_id}/hls/{run}/leave", signedIn, s.liveLeave},
		{"GET", "/api/v1/admin/live/sources", adminOnly, s.adminLiveSources},
		{"POST", "/api/v1/admin/live/sources", adminOnly, s.adminLiveAdd},
		{"PUT", "/api/v1/admin/live/sources/{source_id}", adminOnly, s.adminLiveEdit},
		{"DELETE", "/api/v1/admin/live/sources/{source_id}", adminOnly, s.adminLiveRemove},
		{"POST", "/api/v1/admin/live/sources/{source_id}/refresh", adminOnly, s.adminLiveRefresh},
		{"GET", "/api/v1/admin/live/channels", adminOnly, s.adminLiveChannels},
		{"PUT", "/api/v1/admin/live/channels/{channel_id}", adminOnly, s.adminLiveUpdate},
	}
}

func (s *Server) liveOn() bool { return s.Live != nil && s.Live.Store != nil }

func (s *Server) liveChannels(w http.ResponseWriter, r *http.Request) {
	if !s.liveOn() {
		writeJSON(w, http.StatusOK, map[string]any{"channels": []live.Channel{}})
		return
	}
	list, err := s.Live.Store.Channels(r.Context(), info(r).Policy.CanWatchLive())
	if err == nil {
		err = s.Live.Store.NowNext(r.Context(), list)
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": list})
}

// liveGuide is the grid: each channel the caller may watch with its
// programmes between from and to (Unix milliseconds; now to three hours on
// by default, at most a day).
func (s *Server) liveGuide(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	from, to := now, now.Add(3*time.Hour)
	if v := r.URL.Query().Get("from"); v != "" {
		ms, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "from is Unix milliseconds.")
			return
		}
		from = time.UnixMilli(ms)
		to = from.Add(3 * time.Hour)
	}
	if v := r.URL.Query().Get("to"); v != "" {
		ms, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "to is Unix milliseconds.")
			return
		}
		to = time.UnixMilli(ms)
	}
	if !to.After(from) || to.Sub(from) > live.MaxGuideWindow {
		writeError(w, http.StatusBadRequest, "bad_request", "to must be after from, and at most a day later.")
		return
	}
	if !s.liveOn() {
		writeJSON(w, http.StatusOK, map[string]any{"from": from.UnixMilli(), "to": to.UnixMilli(), "channels": []live.ChannelGuide{}})
		return
	}
	g, err := s.Live.Store.Guide(r.Context(), info(r).Policy.CanWatchLive(), from, to)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from.UnixMilli(), "to": to.UnixMilli(), "channels": g})
}

// logoTypes are the content types the refresher saves logos as, by extension.
var logoTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif"}

func (s *Server) liveLogo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "channel_id")
	if !ok {
		return
	}
	if !s.liveOn() {
		writeError(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	name, err := s.Live.Store.Logo(r.Context(), id, info(r).Policy.CanWatchLive())
	if errors.Is(err, live.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	ctype, known := logoTypes[filepath.Ext(name)]
	if !known || filepath.Base(name) != name {
		writeError(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	f, err := os.Open(filepath.Join(s.Live.LogoDir, name)) //nolint:gosec // a name the refresher wrote, checked above
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		s.internal(w, r, err)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

// liveSources lists every source for Settings: vcrx.yaml's (read-only, and
// marked retired once the file drops them) and the providers added there.
func (s *Server) liveSources(ctx context.Context) ([]live.Source, error) {
	if !s.liveOn() {
		return []live.Source{}, nil
	}
	if s.Live.Refresher != nil {
		return s.Live.Refresher.List(ctx)
	}
	return s.Live.Store.Sources(ctx)
}

func (s *Server) adminLiveSources(w http.ResponseWriter, r *http.Request) {
	sources, err := s.liveSources(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": sources})
}

// liveSource answers with one source as listed, or 404.
func (s *Server) liveSource(w http.ResponseWriter, r *http.Request, code int, id int64) {
	sources, err := s.liveSources(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	for _, src := range sources {
		if src.ID == id {
			writeJSON(w, code, src)
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "No such IPTV provider.")
}

// readTimeout bounds a save's first read of a provider: it finishes even if
// the admin's browser goes away, and gives up after two minutes.
func readTimeout(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Minute)
}

// liveProviderError answers a refused save. Messages never repeat a link.
func (s *Server) liveProviderError(w http.ResponseWriter, r *http.Request, err error) {
	var bad *live.InvalidError
	switch {
	case errors.As(err, &bad):
		writeError(w, http.StatusBadRequest, "bad_request", bad.Msg)
	case errors.Is(err, live.ErrNameTaken):
		writeError(w, http.StatusConflict, "name_taken", "Another IPTV provider, here or in vcrx.yaml, has that name.")
	case errors.Is(err, live.ErrFromConfig):
		writeError(w, http.StatusConflict, "from_config", "This provider is listed in vcrx.yaml; change or remove it there.")
	case errors.Is(err, live.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "No such IPTV provider.")
	case errors.Is(err, context.DeadlineExceeded):
		// The save waits for a read of the provider already running.
		writeError(w, http.StatusServiceUnavailable, "provider_busy", "The provider was being read and did not finish in time. Try again in a minute.")
	default:
		s.internal(w, r, err)
	}
}

// liveProvidersOn answers 404 when the server has no IPTV refresher.
func (s *Server) liveProvidersOn(w http.ResponseWriter) bool {
	if !s.liveOn() || s.Live.Refresher == nil {
		writeError(w, http.StatusNotFound, "not_found", "IPTV is not available on this server.")
		return false
	}
	return true
}

// adminLiveAdd adds a provider and reads its playlist and guide before
// answering, so its channels are listed when the answer arrives. A playlist
// that cannot be read is still added: 201 with the reason in last_error.
func (s *Server) adminLiveAdd(w http.ResponseWriter, r *http.Request) {
	var p live.Provider
	if !readJSON(w, r, &p) || !s.liveProvidersOn(w) {
		return
	}
	ctx, cancel := readTimeout(r)
	defer cancel()
	id, err := s.Live.Refresher.Add(ctx, p)
	if err != nil && id == 0 {
		s.liveProviderError(w, r, err)
		return
	}
	if err != nil {
		s.Log.Warn("live: a provider was added but its first read did not finish", "source", id, "err", err)
	}
	s.liveSource(w, r, http.StatusCreated, id)
}

// adminLiveEdit changes a provider added in Settings and reads it again.
// Empty playlist and guide keep the stored ones.
func (s *Server) adminLiveEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "source_id")
	if !ok {
		return
	}
	var e live.ProviderEdit
	if !readJSON(w, r, &e) || !s.liveProvidersOn(w) {
		return
	}
	ctx, cancel := readTimeout(r)
	defer cancel()
	if err := s.Live.Refresher.Edit(ctx, id, e); err != nil {
		s.liveProviderError(w, r, err)
		return
	}
	s.liveSource(w, r, http.StatusOK, id)
}

// adminLiveRemove deletes a provider added in Settings with its channels and
// guide, and stops anyone watching one of them.
func (s *Server) adminLiveRemove(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "source_id")
	if !ok || !s.liveProvidersOn(w) {
		return
	}
	channels, err := s.Live.Refresher.Remove(r.Context(), id)
	if err != nil && channels == nil {
		s.liveProviderError(w, r, err)
		return
	}
	if s.Live.Streams != nil {
		for _, ch := range channels {
			s.Live.Streams.Stop(ch)
		}
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// adminLiveRefresh reads one playlist again now, then its guide and any new
// logos. It finishes even if the admin's browser goes away, and gives up
// after two minutes.
func (s *Server) adminLiveRefresh(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "source_id")
	if !ok {
		return
	}
	if !s.liveOn() || s.Live.Refresher == nil {
		writeError(w, http.StatusNotFound, "not_found", "No such playlist.")
		return
	}
	ctx, cancel := readTimeout(r)
	defer cancel()
	if err := s.Live.Refresher.ReadNow(ctx, id); errors.Is(err, live.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such playlist.")
		return
	}
	// A failed read is the playlist's problem, not the server's: the reason
	// is in last_error and the channels are as they were.
	s.liveSource(w, r, http.StatusOK, id)
}

func (s *Server) adminLiveChannels(w http.ResponseWriter, r *http.Request) {
	list := []live.Channel{}
	if s.liveOn() {
		var err error
		if list, err = s.Live.Store.AllChannels(r.Context()); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": list})
}

func (s *Server) adminLiveUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "channel_id")
	if !ok {
		return
	}
	var u live.ChannelUpdate
	if !readJSON(w, r, &u) {
		return
	}
	if u.Number != nil && len(*u.Number) > 16 {
		writeError(w, http.StatusBadRequest, "bad_request", "A channel number is at most 16 characters.")
		return
	}
	if !s.liveOn() {
		writeError(w, http.StatusNotFound, "not_found", "No such channel.")
		return
	}
	if err := s.Live.Store.Update(r.Context(), id, u); errors.Is(err, live.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such channel.")
		return
	} else if err != nil {
		s.internal(w, r, err)
		return
	}
	if u.Enabled != nil && !*u.Enabled && s.Live.Streams != nil {
		// Turned off: whoever is watching it stops now.
		s.Live.Streams.Stop(id)
	}
	w.WriteHeader(http.StatusNoContent)
}

// liveTarget is the channel in the path, if the caller may watch it now.
// Every live request asks again, so a grant taken away or a channel turned
// off ends a viewer's stream at their next request.
func (s *Server) liveTarget(w http.ResponseWriter, r *http.Request) (live.WatchTarget, bool) {
	id, ok := pathID(w, r, "channel_id")
	if !ok {
		return live.WatchTarget{}, false
	}
	if !s.liveOn() || s.Live.Streams == nil {
		writeError(w, http.StatusNotFound, "not_found", "No such channel.")
		return live.WatchTarget{}, false
	}
	t, err := s.Live.Store.WatchTarget(r.Context(), id, info(r).Policy.CanWatchLive())
	if errors.Is(err, live.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "No such channel.")
		return live.WatchTarget{}, false
	}
	if err != nil {
		s.internal(w, r, err)
		return live.WatchTarget{}, false
	}
	return t, true
}

// viewer is who is watching: one per signed-in device, so the same account on
// a TV and a phone are two viewers of a pull.
func viewer(r *http.Request) string { return strconv.FormatInt(info(r).Session.ID, 10) }

// liveLeave takes the caller off a channel's pull. The pull stops when its
// last viewer leaves, so changing channel frees a stream at once instead of
// holding it until the minute without requests runs out.
func (s *Server) liveLeave(w http.ResponseWriter, r *http.Request) {
	t, ok := s.liveTarget(w, r)
	if !ok {
		return
	}
	if err := s.Live.Streams.Leave(t.Channel, r.PathValue("run"), viewer(r)); err != nil {
		writeError(w, http.StatusNotFound, "not_found", "That stream has ended. Ask to watch the channel again.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// liveWatch starts the channel's pull, or joins the one running, and
// answers with the playlist to play.
func (s *Server) liveWatch(w http.ResponseWriter, r *http.Request) {
	t, ok := s.liveTarget(w, r)
	if !ok {
		return
	}
	max := 0
	if s.Live.Refresher != nil {
		max = s.Live.Refresher.SourceMax(t.Source)
	}
	run, err := s.Live.Streams.Watch(r.Context(), live.WatchRequest{Channel: t.Channel, Source: t.Source, SourceMax: max, URL: t.URL,
		Playlist: t.Playlist, Viewer: viewer(r)})
	switch {
	case errors.Is(err, live.ErrBusy):
		writeError(w, http.StatusConflict, "streams_busy", "Every live stream is in use. Try again when someone stops watching a channel.")
		return
	case errors.Is(err, live.ErrRefusedAddress):
		s.Log.Warn("live: refused a stream address", "channel", t.Channel)
		writeError(w, http.StatusBadGateway, "stream_refused", "This channel's stream points somewhere the server will not go.")
		return
	case err != nil:
		s.Log.Warn("live: could not start a channel", "channel", t.Channel, "err", err)
		writeError(w, http.StatusBadGateway, "stream_failed", "The channel's stream could not be started.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": run,
		"playlist": fmt.Sprintf("/api/v1/live/channels/%d/hls/%s/index.m3u8", t.Channel, run)})
}

func (s *Server) liveWatchPlaylist(w http.ResponseWriter, r *http.Request) {
	t, ok := s.liveTarget(w, r)
	if !ok {
		return
	}
	b, err := s.Live.Streams.Playlist(r.Context(), t.Channel, r.PathValue("run"), viewer(r))
	switch {
	case errors.Is(err, live.ErrNoStream):
		writeError(w, http.StatusNotFound, "not_found", "That stream has ended. Ask to watch the channel again.")
		return
	case errors.Is(err, context.Canceled):
		return
	case err != nil:
		s.Log.Warn("live: playlist", "channel", t.Channel, "err", err)
		writeError(w, http.StatusBadGateway, "stream_failed", "The channel's stream is not playing.")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(b)
}

// liveWatchStream is the same pull as one endless fragmented MP4, for
// browsers that have no HLS (every one but Safari). It asks the grant again
// every few segments.
func (s *Server) liveWatchStream(w http.ResponseWriter, r *http.Request) {
	t, ok := s.liveTarget(w, r)
	if !ok {
		return
	}
	pol := info(r).Policy
	allowed := func() bool {
		_, err := s.Live.Store.WatchTarget(r.Context(), t.Channel, pol.CanWatchLive())
		return err == nil
	}
	// Headers go out with the first bytes, once the pull has some.
	hw := &lazyHeaders{w: w}
	flush := func() {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	err := s.Live.Streams.Follow(r.Context(), t.Channel, r.PathValue("run"), viewer(r), hw, flush, allowed)
	if hw.started {
		return // mid-stream, an end is just the end
	}
	switch {
	case errors.Is(err, live.ErrNoStream):
		writeError(w, http.StatusNotFound, "not_found", "That stream has ended. Ask to watch the channel again.")
	case err != nil && !errors.Is(err, context.Canceled):
		s.Log.Warn("live: stream", "channel", t.Channel, "err", err)
		writeError(w, http.StatusBadGateway, "stream_failed", "The channel's stream is not playing.")
	}
}

// lazyHeaders sets the stream's headers on its first write.
type lazyHeaders struct {
	w       http.ResponseWriter
	started bool
}

func (l *lazyHeaders) Write(p []byte) (int, error) {
	if !l.started {
		l.started = true
		h := l.w.Header()
		h.Set("Content-Type", "video/mp4")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
	}
	return l.w.Write(p)
}

func (s *Server) liveWatchSegment(w http.ResponseWriter, r *http.Request) {
	t, ok := s.liveTarget(w, r)
	if !ok {
		return
	}
	path, err := s.Live.Streams.Segment(t.Channel, r.PathValue("run"), viewer(r), r.PathValue("segment"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "No such segment.")
		return
	}
	f, err := os.Open(path) //nolint:gosec // a name the stream's playlist uses, checked by Segment
	if err != nil {
		// Slid out of the playlist and deleted, or not written yet.
		writeError(w, http.StatusNotFound, "not_found", "No such segment.")
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "private, max-age=60")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", time.Time{}, f)
}
