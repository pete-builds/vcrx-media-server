package live

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// SourceSpec is a playlist from vcrx.yaml: an http(s) URL, or an absolute path
// to a file on the server, and its XMLTV guide the same way ("" for none).
type SourceSpec struct {
	Name     string
	Location string
	Guide    string
	// MaxStreams is the playlist's own cap on channels pulled at once; 0 is none.
	MaxStreams int
}

// Refresher reads each playlist when the server starts and then every
// Interval, caches channel logos under LogoDir, and reads each guide after
// its playlist and then every GuideInterval. The playlists are vcrx.yaml's
// (Sources) and the providers an admin adds in Settings (Add, Edit, Remove),
// which take effect without a restart.
type Refresher struct {
	Store         *Store
	Sources       []SourceSpec
	Interval      time.Duration
	GuideInterval time.Duration
	LogoDir       string
	Log           *slog.Logger
	// Playlists fetches playlist URLs. The admin chose them, so they may be on
	// the LAN (a tuner or a playlist proxy there). Nil uses a client with a timeout.
	Playlists *http.Client
	// Logos fetches logo URLs, which come from inside a playlist the admin
	// may not have written: public addresses only (PublicOnlyClient).
	Logos *http.Client
	// FileRoots are the only folders a provider added in Settings may name a
	// playlist or guide file in: the config folder and the media roots. A
	// file is checked against them when it is saved and again at every read,
	// symlinks resolved. vcrx.yaml's own files are the operator's and are not.
	FileRoots []string

	// mu guards ids, active and maxs, which Register and every Add, Edit and
	// Remove replace while the refresh loops and the watch path read them.
	mu sync.RWMutex
	// ids are vcrx.yaml's sources by name.
	ids map[string]int64
	// active are the sources read on schedule: vcrx.yaml's and the admin's.
	active []activeSource
	maxs   map[int64]int

	// reloadMu makes each reload's query and swap one step, so two saves
	// that finish together cannot publish an older read of the table last.
	reloadMu sync.Mutex
	// afterReloadQuery, when a test sets it, runs between a reload's query
	// and its swap.
	afterReloadQuery func()

	// busy holds one slot per source, so two reads of one playlist (the
	// schedule and an admin's save), or a read and a save, never interleave.
	busyMu sync.Mutex
	busy   map[int64]chan struct{}
}

// activeSource is a source the schedule reads.
type activeSource struct {
	ID       int64
	Name     string
	HasGuide bool
}

// SourceMax is a source's connection limit (max_streams), 0 for none. A
// provider's limit changed in Settings applies to the next stream started.
func (r *Refresher) SourceMax(id int64) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.maxs[id]
}

// Limits on what a refresh downloads.
const (
	maxPlaylistBytes = 32 << 20
	maxLogoBytes     = 1 << 20
)

// DefaultInterval is how often playlists are read when vcrx.yaml does not say.
const DefaultInterval = 12 * time.Hour

// Register records the sources from vcrx.yaml, matched by name, retires the
// channels of any vcrx.yaml source no longer listed there, and loads the
// providers added in Settings beside them.
func (r *Refresher) Register(ctx context.Context) error {
	ids := map[string]int64{}
	for _, src := range r.Sources {
		id, tookOver, err := r.Store.ensureConfig(ctx, src)
		if err != nil {
			return fmt.Errorf("live_tv source %q: %w", src.Name, err)
		}
		if tookOver {
			r.log().Warn("live tv: a provider added in Settings has the name of a vcrx.yaml source; vcrx.yaml's settings replace it", "source", src.Name)
		}
		ids[src.Name] = id
	}
	keep := make([]int64, 0, len(ids))
	for _, id := range ids {
		keep = append(keep, id)
	}
	n, err := r.Store.RetireUnlisted(ctx, keep)
	if err != nil {
		return fmt.Errorf("live_tv: retiring removed sources: %w", err)
	}
	if n > 0 {
		r.log().Info("live tv: channels of sources no longer in vcrx.yaml marked gone", "channels", n)
	}
	r.mu.Lock()
	r.ids = ids
	r.mu.Unlock()
	return r.reload(ctx)
}

// reload rebuilds the list the schedule reads and the connection limits from
// the database: vcrx.yaml's sources as Register matched them, and every
// provider added in Settings.
func (r *Refresher) reload(ctx context.Context) error {
	r.reloadMu.Lock()
	defer r.reloadMu.Unlock()
	r.mu.RLock()
	ids := r.ids
	r.mu.RUnlock()
	active, maxs, err := r.readSchedule(ctx, ids)
	if err != nil {
		return err
	}
	if r.afterReloadQuery != nil {
		r.afterReloadQuery()
	}
	r.mu.Lock()
	r.active, r.maxs = active, maxs
	r.mu.Unlock()
	return nil
}

// publish is reload after a save has committed. The save is done whatever
// happens to the request, so the schedule and limits catch up on a context of
// their own (a few seconds), not the request's, which may run out while
// reload waits its turn.
func (r *Refresher) publish(ctx context.Context) error {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return r.reload(c)
}

// readSchedule reads the sources the schedule reads and their limits.
func (r *Refresher) readSchedule(ctx context.Context, ids map[string]int64) ([]activeSource, map[int64]int, error) {
	rows, err := r.Store.DB.QueryContext(ctx, `SELECT id, name, origin, max_streams, guide_url IS NOT NULL FROM live_sources ORDER BY name`)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	var active []activeSource
	maxs := map[int64]int{}
	for rows.Next() {
		var src activeSource
		var origin string
		var limit int
		if err := rows.Scan(&src.ID, &src.Name, &origin, &limit, &src.HasGuide); err != nil {
			return nil, nil, err
		}
		if origin == OriginAdmin || ids[src.Name] == src.ID {
			active = append(active, src)
			maxs[src.ID] = limit
		}
	}
	return active, maxs, rows.Err()
}

// snapshot is the sources to read now; a save while a pass runs shows in the next.
func (r *Refresher) snapshot() []activeSource {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]activeSource(nil), r.active...)
}

// scheduled reports whether the schedule reads this source.
func (r *Refresher) scheduled(id int64) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, src := range r.active {
		if src.ID == id {
			return true
		}
	}
	return false
}

// hold takes the source's slot, waiting for a read of it already running.
func (r *Refresher) hold(ctx context.Context, id int64) (func(), error) {
	r.busyMu.Lock()
	if r.busy == nil {
		r.busy = map[int64]chan struct{}{}
	}
	slot := r.busy[id]
	if slot == nil {
		slot = make(chan struct{}, 1)
		r.busy[id] = slot
	}
	r.busyMu.Unlock()
	// A free slot is taken even by a context that has ended, so the caller
	// reaches its own read and records why that failed.
	select {
	case slot <- struct{}{}:
		return func() { <-slot }, nil
	default:
	}
	select {
	case slot <- struct{}{}:
		return func() { <-slot }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Start registers the sources, then refreshes them now and every Interval
// until ctx ends. It runs with no source too: a provider added in Settings
// joins the schedule.
func (r *Refresher) Start(ctx context.Context) error {
	if err := r.Register(ctx); err != nil {
		return err
	}
	every, guides := r.Interval, r.GuideInterval
	if every <= 0 {
		every = DefaultInterval
	}
	if guides <= 0 {
		guides = DefaultGuideInterval
	}
	go func() {
		playlists, guideTick := time.NewTicker(every), time.NewTicker(guides)
		defer playlists.Stop()
		defer guideTick.Stop()
		// The first guides wait for the first playlists: they match its channels.
		r.RefreshAll(ctx)
		r.RefreshGuides(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-playlists.C:
				r.RefreshAll(ctx)
			case <-guideTick.C:
				r.RefreshGuides(ctx)
			}
		}
	}()
	return nil
}

// RefreshAll refreshes every source's playlist in turn, then caches any new
// logos, which can take a while for a thousand channels and so come last.
func (r *Refresher) RefreshAll(ctx context.Context) {
	for _, src := range r.snapshot() {
		// ErrNotFound: removed in Settings since the pass began.
		if err := r.Refresh(ctx, src.ID); err != nil && ctx.Err() == nil && !errors.Is(err, ErrNotFound) {
			r.log().Warn("live tv: playlist refresh failed", "source", src.Name, "err", err)
		}
	}
	r.FetchAllLogos(ctx)
}

// FetchAllLogos caches the logos of every source's channels not cached yet.
func (r *Refresher) FetchAllLogos(ctx context.Context) {
	for _, src := range r.snapshot() {
		r.FetchLogos(ctx, src.ID)
	}
}

// RefreshGuides refreshes every source's guide in turn.
func (r *Refresher) RefreshGuides(ctx context.Context) {
	for _, src := range r.snapshot() {
		if !src.HasGuide {
			continue
		}
		if err := r.RefreshGuide(ctx, src.ID); err != nil && ctx.Err() == nil && !errors.Is(err, ErrNotFound) {
			r.log().Warn("live tv: guide refresh failed", "source", src.Name, "err", err)
		}
	}
}

// ReadNow reads one source's playlist, then its guide, which matches the
// channels just read, then any new logos. A failed read is recorded on the
// source (last_error, guide_error), not returned: it is the playlist's
// problem, not the caller's. ErrNotFound is a source that does not exist or
// is not read on schedule: a vcrx.yaml source the file no longer lists stays
// retired, its channels gone, rather than come back on a click.
func (r *Refresher) ReadNow(ctx context.Context, id int64) error {
	if !r.scheduled(id) {
		return ErrNotFound
	}
	if err := r.Refresh(ctx, id); errors.Is(err, ErrNotFound) {
		return err
	}
	_ = r.RefreshGuide(ctx, id)
	r.FetchLogos(ctx, id)
	return nil
}

// Refresh reads one source's playlist into the channels table. A failure is
// recorded on the source and leaves its channels as they were. Logos are
// FetchLogos, separately, so a guide need not wait behind them.
func (r *Refresher) Refresh(ctx context.Context, sourceID int64) error {
	release, err := r.hold(ctx, sourceID)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			_ = r.Store.Failed(ctx, sourceID, "the playlist was still being read when this read gave up; it is read again on schedule")
		}
		return err
	}
	defer release()
	loc, origin, err := r.Store.playlistOf(ctx, sourceID)
	if err != nil {
		return err
	}
	entries, truncated, err := r.read(ctx, loc, origin == OriginAdmin)
	if err != nil {
		_ = r.Store.Failed(ctx, sourceID, err.Error())
		return err
	}
	if err := r.Store.Sync(ctx, sourceID, entries); err != nil {
		return err
	}
	if truncated {
		_ = r.Store.Failed(ctx, sourceID, fmt.Sprintf("the playlist lists more than %d channels; only the first %d were kept", MaxEntries, MaxEntries))
	}
	return nil
}

func (r *Refresher) read(ctx context.Context, loc string, confined bool) ([]Entry, bool, error) {
	body, err := r.open(ctx, loc, "playlist", confined)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = body.Close() }()
	entries, truncated, err := Parse(io.LimitReader(body, maxPlaylistBytes))
	if err != nil {
		return nil, false, playlistReadError(err)
	}
	return entries, truncated, nil
}

// FetchLogos caches the logos of one source's channels not cached yet.
func (r *Refresher) FetchLogos(ctx context.Context, sourceID int64) {
	if r.Logos == nil || r.LogoDir == "" {
		return
	}
	work, err := r.Store.logosToFetch(ctx, sourceID)
	if err != nil {
		r.log().Warn("live tv: listing logos", "err", err)
		return
	}
	if err := os.MkdirAll(r.LogoDir, 0o750); err != nil {
		r.log().Warn("live tv: logo folder", "err", err)
		return
	}
	failed := 0
	for _, w := range work {
		if ctx.Err() != nil {
			return
		}
		file, err := r.fetchLogo(ctx, w.URL)
		if err != nil {
			failed++
			continue
		}
		if err := r.Store.setLogo(ctx, w.ID, w.URL, file); err != nil {
			r.log().Warn("live tv: saving logo", "err", err)
			return
		}
	}
	if failed > 0 {
		r.log().Info("live tv: some channel logos could not be fetched", "source_id", sourceID, "failed", failed, "of", len(work))
	}
}

// logoTypes are the image types a logo may be, and the extension it is saved with.
var logoTypes = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif"}

// fetchLogo downloads one logo into LogoDir under a name made from its URL,
// so two channels with one logo share the file.
func (r *Refresher) fetchLogo(ctx context.Context, loc string) (string, error) {
	if !strings.HasPrefix(loc, "http://") && !strings.HasPrefix(loc, "https://") {
		return "", errors.New("logo is not http(s)")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, loc, nil)
	if err != nil {
		return "", err
	}
	resp, err := r.Logos.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("logo answered %d", resp.StatusCode)
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	ext, ok := logoTypes[mt]
	if !ok {
		return "", fmt.Errorf("logo is %q, not an image", mt)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxLogoBytes+1))
	if err != nil {
		return "", err
	}
	if len(body) > maxLogoBytes {
		return "", errors.New("logo is larger than 1 MB")
	}
	sum := sha256.Sum256([]byte(loc))
	name := hex.EncodeToString(sum[:16]) + ext
	tmp, err := os.CreateTemp(r.LogoDir, ".logo-*")
	if err != nil {
		return "", err
	}
	_, werr := tmp.Write(body)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return "", errors.Join(werr, cerr)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(r.LogoDir, name)); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return name, nil
}

func (r *Refresher) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}

// redact keeps a failed request's reason without its URL, which may carry
// the account's credentials.
func redact(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		inner := ue.Err
		for inner != nil && errors.As(inner, &ue) {
			inner = ue.Err
		}
		if inner == nil {
			return "the request failed"
		}
		// The reason may quote another link (a redirect's): only its host.
		return scrubLinks(inner.Error())
	}
	return "the request failed"
}

// PublicOnlyClient fetches from public internet addresses only: never
// loopback, private, link-local, carrier-grade NAT, multicast or unspecified,
// checked on the address every connection actually dials, after DNS. Redirects
// are refused. A logo URL comes from inside a playlist, so without this a
// public playlist could make the server call into the LAN.
func PublicOnlyClient(timeout time.Duration) *http.Client {
	d := &net.Dialer{Timeout: timeout, Control: func(_, address string, _ syscall.RawConn) error {
		return checkPublic(address)
	}}
	tr := &http.Transport{DialContext: d.DialContext, Proxy: nil, TLSHandshakeTimeout: timeout, ResponseHeaderTimeout: timeout,
		MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second}
	return &http.Client{Transport: tr, Timeout: 2 * timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func checkPublic(address string) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	a := ap.Addr().Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || cgnat.Contains(a) {
		return fmt.Errorf("%s is not a public address", a)
	}
	return nil
}
