package live

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// secret stands in for a provider account's password: no answer, error,
// log line or listing may ever contain it.
const secret = "s3cretpass"

// fakeProvider serves an Xtream-style playlist and guide, with the account in
// the query as real providers have it. Its playlist lists channels until
// set changes them.
type fakeProvider struct {
	srv      *httptest.Server
	mu       sync.Mutex
	playlist string
	hits     atomic.Int32
}

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	p := &fakeProvider{playlist: "#EXTM3U\n" +
		"#EXTINF:-1 tvg-id=\"harbor.news\" tvg-chno=\"5\",Harbor News\nhttp://127.0.0.1:9/live/user/" + secret + "/1.ts\n" +
		"#EXTINF:-1 tvg-id=\"harbor.wx\" tvg-chno=\"6\",Harbor Weather\nhttp://127.0.0.1:9/live/user/" + secret + "/2.ts\n"}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("password") != secret {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/get.php":
			p.hits.Add(1)
			p.mu.Lock()
			body := p.playlist
			p.mu.Unlock()
			_, _ = w.Write([]byte(body))
		case "/xmltv.php":
			now := time.Now().UTC()
			_, _ = fmt.Fprintf(w, `<tv><channel id="harbor.news"><display-name>Harbor News</display-name></channel>
<programme channel="harbor.news" start="%s +0000" stop="%s +0000"><title>Harbor Bulletin</title></programme></tv>`,
				now.Add(-time.Hour).Format("20060102150405"), now.Add(time.Hour).Format("20060102150405"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *fakeProvider) set(playlist string) {
	p.mu.Lock()
	p.playlist = playlist
	p.mu.Unlock()
}

func (p *fakeProvider) playlistURL() string {
	return p.srv.URL + "/get.php?username=user&password=" + secret + "&type=m3u_plus"
}

func (p *fakeProvider) guideURL() string {
	return p.srv.URL + "/xmltv.php?username=user&password=" + secret
}

// providerRig is a refresher with a config folder and a media root as its file roots.
type providerRig struct {
	r             *Refresher
	s             *Store
	config, media string
	logs          *bytes.Buffer
}

func newRig(t *testing.T, sources ...SourceSpec) *providerRig {
	t.Helper()
	dir := t.TempDir()
	g := &providerRig{s: &Store{DB: newDB(t)}, config: filepath.Join(dir, "config"), media: filepath.Join(dir, "media"), logs: &bytes.Buffer{}}
	for _, d := range []string{g.config, g.media} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	g.r = &Refresher{Store: g.s, Sources: sources, FileRoots: []string{g.config, g.media},
		Log: slog.New(slog.NewTextHandler(&lockedWriter{w: g.logs}, nil))}
	if err := g.r.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
	return g
}

// restart is the same database under a new process, with these vcrx.yaml sources.
func (g *providerRig) restart(t *testing.T, sources ...SourceSpec) {
	t.Helper()
	g.r = &Refresher{Store: g.s, Sources: sources, FileRoots: g.r.FileRoots, Log: g.r.Log}
	if err := g.r.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
}

type lockedWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func (g *providerRig) source(t *testing.T, id int64) Source {
	t.Helper()
	list, err := g.r.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("source %d not listed", id)
	return Source{}
}

func (g *providerRig) programs(t *testing.T) int {
	t.Helper()
	var n int
	if err := g.s.DB.QueryRow(`SELECT COUNT(*) FROM programs`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRedact(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"http://provider.example:8080/get.php?username=u&password=" + secret: "http://provider.example:8080/…",
		"http://provider.example/live/u/" + secret + "/1.ts":                 "http://provider.example/…",
		"https://u:" + secret + "@provider.example/list.m3u":                 "https://provider.example/…",
		"https://u:" + secret + "@provider.example":                          "https://provider.example/…",
		"https://provider.example/":                                          "https://provider.example",
		"https://provider.example":                                           "https://provider.example",
		"https://provider.example#" + secret:                                 "https://provider.example/…",
		"/config/iptv/provider.m3u":                                          "/config/iptv/provider.m3u",
		"http://provider.example:" + secret + "/x":                           "(hidden link)",
		// An account the parser takes for part of the host: never shown.
		"http://user:9876/54" + secret + "@provider.example/get.php": "(hidden link)",
		"http://provider.example;password=" + secret + "/x":          "(hidden link)",
		// A password with an unescaped ? or #: the parser ends the host early.
		"http://user:98?76" + secret + "@iptv.example/get.php":            "(hidden link)",
		"http://user:98#76" + secret + "@iptv.example/get.php":            "(hidden link)",
		"http://alice:1234?" + secret + "@iptv.example:8080/playlist.m3u": "(hidden link)",
		"relative/" + secret + ".m3u":                                     "(hidden)",
	} {
		got := Redact(in)
		if got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
		if strings.Contains(got, secret) {
			t.Errorf("Redact(%q) kept the password: %q", in, got)
		}
	}
}

func TestScrubLinks(t *testing.T) {
	t.Parallel()
	in := "[http @ 0x1] HTTP error 403 Forbidden\nhttp://provider.example:8080/live/u/" + secret + "/1.ts: Server returned 403 Forbidden (access denied)\n" +
		"[hls @ 0x2] Opening 'https://cdn.example/a/b.m3u8?token=" + secret + "' for reading" +
		"\n[http @ 0x3] Opening 'http://user:98?76" + secret + "@iptv.example/get.php' for reading"
	got := scrubLinks(in)
	if strings.Contains(got, secret) {
		t.Fatalf("scrubLinks kept the password: %s", got)
	}
	// The user name and the start of a password the parser took for the host.
	if strings.Contains(got, "user:98") || !strings.Contains(got, "(link hidden)") {
		t.Errorf("scrubLinks showed part of an account as a host: %s", got)
	}
	for _, want := range []string{"http://provider.example:8080/…", "https://cdn.example/…", "Server returned 403 Forbidden"} {
		if !strings.Contains(got, want) {
			t.Errorf("scrubLinks lost %q: %s", want, got)
		}
	}
}

// An admin adds a provider, and its channels and guide are there when Add
// returns; edits keep its id, so the admin's channel numbers survive; the
// connection limit changes for the next stream; removing it takes its
// channels and guide with it, and the schedule stops reading it.
func TestAProviderAddedInSettings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := newFakeProvider(t)
	g := newRig(t)

	id, err := g.r.Add(ctx, Provider{Name: "Harbor IPTV", Playlist: p.playlistURL(), Guide: p.guideURL(), MaxStreams: 1})
	if err != nil {
		t.Fatal(err)
	}
	all, _ := g.s.AllChannels(ctx)
	if names(all) != "Harbor News,Harbor Weather" {
		t.Fatalf("channels after Add: %q", names(all))
	}
	if n := g.programs(t); n != 1 {
		t.Errorf("programmes after Add: %d, want 1 (the guide is read at once too)", n)
	}
	src := g.source(t, id)
	if src.Origin != OriginAdmin || src.Retired || src.ChannelCount != 2 || src.MaxStreams != 1 || src.LastError != nil {
		t.Errorf("listed as %+v", src)
	}
	if src.Playlist != p.srv.URL+"/…" || src.Guide == nil || *src.Guide != p.srv.URL+"/…" {
		t.Errorf("locations listed as %q and %v, want the host only", src.Playlist, src.Guide)
	}
	if g.r.SourceMax(id) != 1 {
		t.Errorf("SourceMax %d after Add, want 1", g.r.SourceMax(id))
	}

	// The admin numbers a channel and turns one off; an edit keeps both.
	news := all[0].ID
	n7 := "7"
	off := false
	if err := g.s.Update(ctx, news, ChannelUpdate{Number: &n7}); err != nil {
		t.Fatal(err)
	}
	if err := g.s.Update(ctx, all[1].ID, ChannelUpdate{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	rename, two := "Harbor", 2
	before := p.hits.Load()
	if err := g.r.Edit(ctx, id, ProviderEdit{Name: &rename, MaxStreams: &two}); err != nil {
		t.Fatal(err)
	}
	if p.hits.Load() != before+1 {
		t.Errorf("an edit read the playlist %d times, want once", p.hits.Load()-before)
	}
	if g.r.SourceMax(id) != 2 {
		t.Errorf("SourceMax %d after the edit, want 2: a new limit applies to the next stream", g.r.SourceMax(id))
	}
	all, _ = g.s.AllChannels(ctx)
	kept := 0
	for _, c := range all {
		if (c.ID == news && c.Number != nil && *c.Number == "7" && *c.Enabled) || (c.ID != news && c.Name == "Harbor Weather" && !*c.Enabled) {
			kept++
		}
	}
	if len(all) != 2 || kept != 2 {
		t.Errorf("after the edit the channels are %+v, want the admin's number and switch kept", all)
	}
	if src := g.source(t, id); src.Name != "Harbor" || src.Guide == nil {
		t.Errorf("after the edit: %+v (an empty guide field keeps the guide)", src)
	}
	// The redacted link sent back as it was shown changes nothing.
	shown := g.source(t, id).Playlist
	if err := g.r.Edit(ctx, id, ProviderEdit{Playlist: shown}); err != nil {
		t.Fatalf("sending back the redacted link: %v", err)
	}
	if loc, _ := g.s.SourceURL(ctx, id); loc != p.playlistURL() {
		t.Errorf("the stored link changed when the redacted form came back")
	}
	// Removing the guide takes its programmes.
	if err := g.r.Edit(ctx, id, ProviderEdit{RemoveGuide: true}); err != nil {
		t.Fatal(err)
	}
	if n := g.programs(t); n != 0 || g.source(t, id).HasGuide {
		t.Errorf("after removing the guide: %d programmes, has_guide %v", n, g.source(t, id).HasGuide)
	}

	// The schedule reads it: a channel the provider adds shows up.
	p.set("#EXTM3U\n#EXTINF:-1 tvg-id=\"harbor.news\",Harbor News\nhttp://127.0.0.1:9/1.ts\n#EXTINF:-1,Harbor Sports\nhttp://127.0.0.1:9/3.ts\n")
	g.r.RefreshAll(ctx)
	if got, _ := g.s.Channels(ctx, true); names(got) != "Harbor News,Harbor Sports" {
		t.Errorf("after the scheduled read: %q", names(got))
	}

	// Removed: its channels and guide go, and the schedule no longer reads it.
	if err := g.r.Edit(ctx, id, ProviderEdit{Guide: p.guideURL()}); err != nil {
		t.Fatal(err)
	}
	if g.programs(t) == 0 {
		t.Fatal("the guide put back has no programmes")
	}
	gone, err := g.r.Remove(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(gone) != 3 {
		t.Errorf("Remove returned %d channels to stop, want 3", len(gone))
	}
	if all, _ := g.s.AllChannels(ctx); len(all) != 0 {
		t.Errorf("channels left after Remove: %q", names(all))
	}
	if n := g.programs(t); n != 0 {
		t.Errorf("programmes left after Remove: %d", n)
	}
	if list, _ := g.r.List(ctx); len(list) != 0 {
		t.Errorf("sources after Remove: %+v", list)
	}
	if g.r.SourceMax(id) != 0 || len(g.r.snapshot()) != 0 {
		t.Errorf("the removed provider is still scheduled or limited")
	}
	before = p.hits.Load()
	g.r.RefreshAll(ctx)
	if p.hits.Load() != before {
		t.Error("the schedule read a removed provider")
	}
	if _, err := g.r.Remove(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("removing it twice: %v", err)
	}
	if err := g.r.Edit(ctx, id, ProviderEdit{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("editing a removed provider: %v", err)
	}
	if strings.Contains(g.logs.String(), secret) {
		t.Errorf("a log line carries the password: %s", g.logs.String())
	}
}

// vcrx.yaml's sources are read-only in Settings, and their names are taken.
func TestConfigSourcesAreReadOnlyAndTheirNamesTaken(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	list := filepath.Join(t.TempDir(), "yaml.m3u")
	if err := os.WriteFile(list, []byte("#EXTM3U\n#EXTINF:-1,Yaml News\nhttps://s.example/n.m3u8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := newRig(t, SourceSpec{Name: "From YAML", Location: list, MaxStreams: 1})
	yaml := g.r.ids["From YAML"]
	if g.r.SourceMax(yaml) != 1 {
		t.Errorf("vcrx.yaml's max_streams: SourceMax %d, want 1", g.r.SourceMax(yaml))
	}
	file := filepath.Join(g.config, "a.m3u")
	if err := os.WriteFile(file, []byte("#EXTM3U\n#EXTINF:-1,A\nhttps://s.example/a.m3u8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := g.r.Add(ctx, Provider{Name: "From YAML", Playlist: file}); !errors.Is(err, ErrNameTaken) {
		t.Errorf("adding vcrx.yaml's name: %v, want ErrNameTaken", err)
	}
	id, err := g.r.Add(ctx, Provider{Name: "Mine", Playlist: file})
	if err != nil {
		t.Fatal(err)
	}
	other, err := g.r.Add(ctx, Provider{Name: "Other", Playlist: file})
	if err != nil {
		t.Fatal(err)
	}
	mine := "Mine"
	if err := g.r.Edit(ctx, other, ProviderEdit{Name: &mine}); !errors.Is(err, ErrNameTaken) {
		t.Errorf("renaming to another provider's name: %v, want ErrNameTaken", err)
	}
	if _, err := g.r.Add(ctx, Provider{Name: "Mine", Playlist: file}); !errors.Is(err, ErrNameTaken) {
		t.Errorf("adding a name twice: %v, want ErrNameTaken", err)
	}
	taken := "From YAML"
	if err := g.r.Edit(ctx, id, ProviderEdit{Name: &taken}); !errors.Is(err, ErrNameTaken) {
		t.Errorf("renaming to vcrx.yaml's name: %v, want ErrNameTaken", err)
	}
	if err := g.r.Edit(ctx, yaml, ProviderEdit{Name: &taken}); !errors.Is(err, ErrFromConfig) {
		t.Errorf("editing vcrx.yaml's source: %v, want ErrFromConfig", err)
	}
	if _, err := g.r.Remove(ctx, yaml); !errors.Is(err, ErrFromConfig) {
		t.Errorf("removing vcrx.yaml's source: %v, want ErrFromConfig", err)
	}
	if src := g.source(t, yaml); src.Origin != OriginConfig || src.Retired || src.Playlist != list {
		t.Errorf("vcrx.yaml's source listed as %+v", src)
	}
}

// A restart keeps the providers added in Settings: vcrx.yaml no longer
// listing a source retires only its own sources' channels.
func TestARestartKeepsProvidersAddedInSettings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := newFakeProvider(t)
	yamlList := filepath.Join(t.TempDir(), "yaml.m3u")
	if err := os.WriteFile(yamlList, []byte("#EXTM3U\n#EXTINF:-1,Yaml News\nhttps://s.example/n.m3u8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := SourceSpec{Name: "From YAML", Location: yamlList}
	g := newRig(t, spec)
	yaml := g.r.ids["From YAML"]
	if err := g.r.Refresh(ctx, yaml); err != nil {
		t.Fatal(err)
	}
	id, err := g.r.Add(ctx, Provider{Name: "Harbor", Playlist: p.playlistURL(), MaxStreams: 3})
	if err != nil {
		t.Fatal(err)
	}

	g.restart(t, spec)
	if got, _ := g.s.Channels(ctx, true); names(got) != "Harbor News,Harbor Weather,Yaml News" {
		t.Errorf("after a restart: %q", names(got))
	}
	if g.r.SourceMax(id) != 3 || len(g.r.snapshot()) != 2 {
		t.Errorf("after a restart the provider is not scheduled with its limit: max %d, %d scheduled", g.r.SourceMax(id), len(g.r.snapshot()))
	}

	// vcrx.yaml drops its source: its channels go, the provider's stay.
	g.restart(t)
	if got, _ := g.s.Channels(ctx, true); names(got) != "Harbor News,Harbor Weather" {
		t.Errorf("after vcrx.yaml dropped its source: %q", names(got))
	}
	if src := g.source(t, yaml); !src.Retired {
		t.Errorf("the dropped vcrx.yaml source is not marked retired: %+v", src)
	}
	// Read now on it is refused, and its channels stay gone.
	if err := g.r.ReadNow(ctx, yaml); !errors.Is(err, ErrNotFound) {
		t.Errorf("ReadNow on a retired vcrx.yaml source: %v, want ErrNotFound", err)
	}
	if got, _ := g.s.Channels(ctx, true); strings.Contains(names(got), "Yaml News") {
		t.Errorf("a retired source's channels came back: %q", names(got))
	}
	if src := g.source(t, id); src.Retired {
		t.Errorf("the provider added here is marked retired: %+v", src)
	}
}

// A provider added under the name of a source vcrx.yaml dropped takes its
// place, keeping its channels' numbers; vcrx.yaml naming a provider added
// in Settings takes it over at the next start.
func TestNamesMoveBetweenTheFileAndSettings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := newFakeProvider(t)
	spec := SourceSpec{Name: "Harbor", Location: p.playlistURL(), Guide: p.guideURL()}
	g := newRig(t, spec)
	old := g.r.ids["Harbor"]
	if err := g.r.Refresh(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err := g.r.RefreshGuide(ctx, old); err != nil || g.programs(t) != 1 {
		t.Fatalf("vcrx.yaml's guide: %v, %d programmes", err, g.programs(t))
	}
	all, _ := g.s.AllChannels(ctx)
	n9 := "9"
	if err := g.s.Update(ctx, all[0].ID, ChannelUpdate{Number: &n9}); err != nil {
		t.Fatal(err)
	}
	g.restart(t) // vcrx.yaml drops it
	id, err := g.r.Add(ctx, Provider{Name: "Harbor", Playlist: p.playlistURL()})
	if err != nil {
		t.Fatal(err)
	}
	if id != old {
		t.Errorf("the provider got id %d, want the retired source's %d", id, old)
	}
	// It took the name with no guide: vcrx.yaml's programmes went with it.
	if n, src := g.programs(t), g.source(t, id); n != 0 || src.HasGuide || src.GuideRefreshedAt != nil || src.ProgramCount != 0 {
		t.Errorf("after taking over a retired source with a guide: %d programmes, %+v", n, src)
	}
	got, _ := g.s.Channels(ctx, true)
	if names(got) != "Harbor Weather,Harbor News" || got[1].Number == nil || *got[1].Number != "9" {
		t.Errorf("after moving to Settings: %+v", got)
	}

	g.restart(t, spec) // and back into vcrx.yaml
	if src := g.source(t, old); src.Origin != OriginConfig || src.Retired {
		t.Errorf("vcrx.yaml did not take it back: %+v", src)
	}
	if !strings.Contains(g.logs.String(), "vcrx.yaml's settings replace it") || strings.Contains(g.logs.String(), secret) {
		t.Errorf("the take-over log: %s", g.logs.String())
	}
}

// A file named in Settings must be a regular file under the config folder or
// a media root, symlinks resolved, when it is saved and again when it is read.
func TestProviderFilesStayUnderTheRoots(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	g := newRig(t)
	outside := filepath.Join(t.TempDir(), "outside.m3u")
	m3u := "#EXTM3U\n#EXTINF:-1,Outside\nhttps://s.example/o.m3u8\n"
	if err := os.WriteFile(outside, []byte(m3u), 0o600); err != nil {
		t.Fatal(err)
	}
	inConfig := filepath.Join(g.config, "iptv", "list.m3u")
	inMedia := filepath.Join(g.media, "list.m3u")
	for _, f := range []string{inConfig, inMedia} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(strings.ReplaceAll(m3u, "Outside", "Inside")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(g.config, "link.m3u")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	refused := map[string]string{
		outside: "under the config folder",
		link:    "under the config folder",
		g.config + "/../" + filepath.Base(g.config) + "/../outside.m3u": "under the config folder",
		"iptv/list.m3u":                                                   "starting with /",
		filepath.Join(g.config, "missing.m3u"):                            "There is no playlist file",
		filepath.Join(g.config, "iptv"):                                   "not a file",
		"ftp://provider.example/list.m3u":                                 "http:// or https://",
		"http://user:9876/54" + secret + "@provider.example/get.php":      "characters a host cannot have",
		"http://provider.example;password=" + secret + "/x":               "characters a host cannot have",
		"http://user:98?76" + secret + "@iptv.example/get.php":            "characters a host cannot have",
		"http://user:98#76" + secret + "@iptv.example/get.php":            "characters a host cannot have",
		"http://alice:1234?" + secret + "@iptv.example:8080/playlist.m3u": "characters a host cannot have",
		"http://pro%76ider.example/x":                                     "not a valid",
		"file://" + outside:                                               "http:// or https://",
		"http://":                                                         "not a valid",
		"":                                                                "Give the playlist",
	}
	for loc, want := range refused {
		_, err := g.r.Add(ctx, Provider{Name: "X", Playlist: loc})
		var bad *InvalidError
		if !errors.As(err, &bad) || !strings.Contains(bad.Msg, want) {
			t.Errorf("Add with %q: %v, want refused with %q", loc, err, want)
		}
	}
	if _, err := g.r.Add(ctx, Provider{Name: "Guide outside", Playlist: inConfig, Guide: outside}); err == nil {
		t.Error("a guide outside the roots was saved")
	}
	if list, _ := g.r.List(ctx); len(list) != 0 {
		t.Fatalf("refused providers were saved: %+v", list)
	}
	for i, loc := range []string{inConfig, inMedia, "HTTP://127.0.0.1:1/list.m3u"} {
		if _, err := g.r.Add(ctx, Provider{Name: fmt.Sprint("ok", i), Playlist: loc}); err != nil {
			t.Errorf("Add with %q: %v", loc, err)
		}
	}
	if loc, _ := g.s.SourceURL(ctx, g.source(t, 3).ID); loc != "http://127.0.0.1:1/list.m3u" {
		t.Errorf("an upper-case scheme is stored as %q", loc)
	}

	// Saved inside, then swapped for a symlink out: the read refuses it, and
	// the outside file's channels never arrive.
	id := g.source(t, 1).ID
	if err := os.Remove(inConfig); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, inConfig); err != nil {
		t.Fatal(err)
	}
	if err := g.r.Refresh(ctx, id); err == nil {
		t.Fatal("a provider's file swapped for a symlink out of the config folder was read")
	}
	if got, _ := g.s.Channels(ctx, true); strings.Contains(names(got), "Outside") {
		t.Errorf("the outside file was read: %q", names(got))
	}
	if msg := g.source(t, id).LastError; msg == nil || !strings.Contains(*msg, "not a regular file under the config folder") {
		t.Errorf("last_error %v", msg)
	}
}

// A file under the config folder may hold anything (vcrx.yaml, a key), so a
// playlist or guide that does not parse is never quoted back; nor is a link
// with a password in any error, last_error or log line.
func TestReadErrorsQuoteNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	g := newRig(t)
	notM3U := filepath.Join(g.config, "vcrx.yaml")
	badXML := filepath.Join(g.config, "guide.xml")
	list := filepath.Join(g.config, "list.m3u")
	files := map[string]string{
		notM3U: "tmdb_api_key: " + secret + "\n",
		badXML: "<tv><programme channel=\"a\">&" + secret + ";</programme><" + secret + "></tv>",
		list:   "#EXTM3U\n#EXTINF:-1,A\nhttps://s.example/a.m3u8\n",
	}
	for f, body := range files {
		if err := os.WriteFile(f, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	id, err := g.r.Add(ctx, Provider{Name: "Not M3U", Playlist: notM3U})
	if err != nil {
		t.Fatal(err)
	}
	if msg := g.source(t, id).LastError; msg == nil || !strings.Contains(*msg, "not an M3U playlist") {
		t.Errorf("last_error for a file that is not M3U: %v", msg)
	}
	id, err = g.r.Add(ctx, Provider{Name: "Bad guide", Playlist: list, Guide: badXML})
	if err != nil {
		t.Fatal(err)
	}
	if msg := g.source(t, id).GuideError; msg == nil || !strings.Contains(*msg, "not valid XML (line 1)") {
		t.Errorf("guide_error for broken XML: %v", msg)
	}

	// A link that fails three ways: refused, redirected to a dead end, and an error status.
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/moved":
			http.Redirect(w, r, "http://127.0.0.1:1/get.php?password="+secret, http.StatusFound)
		default:
			http.Error(w, secret, http.StatusForbidden)
		}
	}))
	t.Cleanup(redirect.Close)
	for i, loc := range []string{"http://127.0.0.1:1/get.php?username=u&password=" + secret, redirect.URL + "/moved?password=" + secret,
		redirect.URL + "/denied?password=" + secret} {
		id, err := g.r.Add(ctx, Provider{Name: fmt.Sprint("Failing ", i), Playlist: loc, Guide: loc})
		if err != nil {
			t.Fatal(err)
		}
		src := g.source(t, id)
		if src.LastError == nil || src.GuideError == nil {
			t.Errorf("%s: no last_error or guide_error: %+v", Redact(loc), src)
		}
	}
	g.r.RefreshAll(ctx)
	g.r.RefreshGuides(ctx)
	list2, _ := g.r.List(ctx)
	all := fmt.Sprintf("%+v %s", list2, g.logs.String())
	for _, src := range list2 {
		if src.LastError != nil {
			all += *src.LastError
		}
		if src.GuideError != nil {
			all += *src.GuideError
		}
	}
	if strings.Contains(all, secret) {
		t.Errorf("a password or file content reached a listing, error or log line: %s", all)
	}
	if !strings.Contains(g.logs.String(), "playlist refresh failed") {
		t.Errorf("the failures were not logged at all (the check above proves nothing): %s", g.logs.String())
	}
}

func TestProviderFieldsAreChecked(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	g := newRig(t)
	file := filepath.Join(g.config, "a.m3u")
	if err := os.WriteFile(file, []byte("#EXTM3U\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []Provider{
		{Name: " ", Playlist: file},
		{Name: strings.Repeat("x", 101), Playlist: file},
		{Name: "tab\tname", Playlist: file},
		{Name: "ok", Playlist: file, MaxStreams: -1},
		{Name: "ok", Playlist: file, MaxStreams: MaxProviderStreams + 1},
	} {
		var bad *InvalidError
		if _, err := g.r.Add(ctx, p); !errors.As(err, &bad) {
			t.Errorf("Add(%q, max %d): %v, want refused", p.Name, p.MaxStreams, err)
		}
	}
	id, err := g.r.Add(ctx, Provider{Name: "  Trimmed  ", Playlist: file, MaxStreams: MaxProviderStreams})
	if err != nil {
		t.Fatal(err)
	}
	if src := g.source(t, id); src.Name != "Trimmed" || src.MaxStreams != MaxProviderStreams {
		t.Errorf("saved as %+v", src)
	}
}

// Saves and the schedule run at once without a data race (go test -race).
func TestProvidersChangeWhileTheScheduleRuns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := newFakeProvider(t)
	g := newRig(t)
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				g.r.RefreshAll(ctx)
				g.r.RefreshGuides(ctx)
				_ = g.r.SourceMax(1)
			}
		}
	}()
	for i := 0; i < 5; i++ {
		id, err := g.r.Add(ctx, Provider{Name: fmt.Sprint("P", i), Playlist: p.playlistURL(), Guide: p.guideURL(), MaxStreams: i})
		if err != nil {
			t.Fatal(err)
		}
		limit := i + 1
		if err := g.r.Edit(ctx, id, ProviderEdit{MaxStreams: &limit}); err != nil {
			t.Fatal(err)
		}
		if _, err := g.r.Remove(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
	var orphans int
	if err := g.s.DB.QueryRow(`SELECT COUNT(*) FROM channels WHERE source_id NOT IN (SELECT id FROM live_sources)`).Scan(&orphans); err != nil {
		t.Fatal(err)
	}
	if orphans != 0 {
		t.Errorf("%d channels outlived their provider", orphans)
	}
}

// Two saves that finish together: the later read of the table is the one
// kept, so neither leaves a stale limit nor an added provider off the
// schedule. The first part forces the order that lost an update before
// reloads were serialized; the second is the reviewer's stress run.
func TestConcurrentSavesKeepTheScheduleCurrent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	g := newRig(t)
	file := filepath.Join(g.config, "a.m3u")
	if err := os.WriteFile(file, []byte("#EXTM3U\n#EXTINF:-1,A\nhttps://s.example/a.m3u8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := g.r.Add(ctx, Provider{Name: "A", Playlist: file})
	if err != nil {
		t.Fatal(err)
	}
	b, err := g.r.Add(ctx, Provider{Name: "B", Playlist: file})
	if err != nil {
		t.Fatal(err)
	}

	// A's reload reads the table, then waits (at most half a second) for B's
	// whole save before it publishes what it read.
	queried, bDone := make(chan struct{}), make(chan struct{})
	// Only the first reload waits (not a sync.Once, whose Do would hold B's
	// reload too); B's goes straight on.
	var first atomic.Bool
	g.r.afterReloadQuery = func() {
		if !first.CompareAndSwap(false, true) {
			return
		}
		close(queried)
		select {
		case <-bDone:
		case <-time.After(500 * time.Millisecond):
		}
	}
	five, seven := 5, 7
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := g.r.Edit(ctx, a, ProviderEdit{MaxStreams: &five}); err != nil {
			t.Error(err)
		}
	}()
	<-queried
	go func() {
		defer wg.Done()
		defer close(bDone)
		if err := g.r.Edit(ctx, b, ProviderEdit{MaxStreams: &seven}); err != nil {
			t.Error(err)
		}
	}()
	wg.Wait()
	g.r.afterReloadQuery = nil
	if g.r.SourceMax(a) != 5 || g.r.SourceMax(b) != 7 {
		t.Fatalf("after two saves at once the limits in memory are A=%d B=%d, want 5 and 7", g.r.SourceMax(a), g.r.SourceMax(b))
	}

	stale := 0
	for i := 1; i <= 300; i++ {
		limit := i%60 + 1
		var wg sync.WaitGroup
		for _, id := range []int64{a, b} {
			wg.Add(1)
			go func(id int64) {
				defer wg.Done()
				l := limit
				if err := g.r.Edit(ctx, id, ProviderEdit{MaxStreams: &l}); err != nil {
					t.Error(err)
				}
			}(id)
		}
		wg.Wait()
		if g.r.SourceMax(a) != limit || g.r.SourceMax(b) != limit {
			stale++
		}
	}
	missing := 0
	for i := 0; i < 200; i++ {
		x, err := g.r.Add(ctx, Provider{Name: fmt.Sprint("X", i), Playlist: file})
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var y int64
		wg.Add(2)
		go func() { defer wg.Done(); _, _ = g.r.Remove(ctx, x) }()
		go func() {
			defer wg.Done()
			var err error
			if y, err = g.r.Add(ctx, Provider{Name: fmt.Sprint("Y", i), Playlist: file}); err != nil {
				t.Error(err)
			}
		}()
		wg.Wait()
		if !g.r.scheduled(y) {
			missing++
		}
	}
	if stale > 0 || missing > 0 {
		t.Errorf("stale in-memory state: %d of 300 stale limits, %d of 200 added providers off the schedule", stale, missing)
	}
}

// An edit that drops the guide while a read of that guide is under way
// waits for the read, then clears what it wrote: no programme survives.
func TestAnEditWaitsForAGuideReadInFlight(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	g := newRig(t)
	var block atomic.Bool
	started, release := make(chan struct{}, 1), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		now := time.Now().UTC()
		_, _ = fmt.Fprintf(w, `<tv><channel id="a"><display-name>A</display-name></channel>
<programme channel="a" start="%s +0000" stop="%s +0000"><title>Bulletin</title></programme>`,
			now.Add(-time.Hour).Format("20060102150405"), now.Add(time.Hour).Format("20060102150405"))
		if block.Load() {
			w.(http.Flusher).Flush()
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		_, _ = io.WriteString(w, "</tv>")
	}))
	t.Cleanup(srv.Close)
	list := filepath.Join(g.config, "a.m3u")
	if err := os.WriteFile(list, []byte("#EXTM3U\n#EXTINF:-1 tvg-id=\"a\",A\nhttps://s.example/a.m3u8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id, err := g.r.Add(ctx, Provider{Name: "A", Playlist: list, Guide: srv.URL + "/guide.xml"})
	if err != nil {
		t.Fatal(err)
	}
	if g.programs(t) != 1 {
		t.Fatalf("%d programmes after Add, want 1", g.programs(t))
	}

	block.Store(true)
	reading := make(chan error, 1)
	go func() { reading <- g.r.RefreshGuide(ctx, id) }()
	<-started
	editing := make(chan error, 1)
	go func() { editing <- g.r.Edit(ctx, id, ProviderEdit{RemoveGuide: true}) }()
	// Give the edit time to write, if it does not wait for the read.
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		var guide *string
		if err := g.s.DB.QueryRow(`SELECT guide_url FROM live_sources WHERE id = ?`, id).Scan(&guide); err == nil && guide == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(release)
	if err := <-reading; err != nil {
		t.Fatal(err)
	}
	if err := <-editing; err != nil {
		t.Fatal(err)
	}
	if n, src := g.programs(t), g.source(t, id); n != 0 || src.HasGuide || src.ProgramCount != 0 {
		t.Errorf("after the guide was removed during a read: %d programmes, %+v", n, src)
	}
}

// A removed provider's id is never given to another, so a page still open
// on it cannot edit or remove its successor; nor does vcrx.yaml reuse it.
func TestARemovedProvidersIDIsNeverReused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	g := newRig(t)
	file := filepath.Join(g.config, "a.m3u")
	if err := os.WriteFile(file, []byte("#EXTM3U\n#EXTINF:-1,A\nhttps://s.example/a.m3u8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	first, err := g.r.Add(ctx, Provider{Name: "First", Playlist: file})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.r.Remove(ctx, first); err != nil {
		t.Fatal(err)
	}
	second, err := g.r.Add(ctx, Provider{Name: "Second", Playlist: file, MaxStreams: 2})
	if err != nil {
		t.Fatal(err)
	}
	if second <= first {
		t.Fatalf("the next provider got id %d, at or below the removed one's %d", second, first)
	}
	one := 1
	if err := g.r.Edit(ctx, first, ProviderEdit{MaxStreams: &one}); !errors.Is(err, ErrNotFound) {
		t.Errorf("editing the removed id: %v, want ErrNotFound", err)
	}
	if _, err := g.r.Remove(ctx, first); !errors.Is(err, ErrNotFound) {
		t.Errorf("removing the removed id: %v, want ErrNotFound", err)
	}
	if src := g.source(t, second); src.Name != "Second" || src.MaxStreams != 2 || src.ChannelCount != 1 {
		t.Errorf("the new provider was touched: %+v", src)
	}
	if _, err := g.r.Remove(ctx, second); err != nil {
		t.Fatal(err)
	}
	g.restart(t, SourceSpec{Name: "From YAML", Location: file})
	if y := g.r.ids["From YAML"]; y <= second {
		t.Errorf("a new vcrx.yaml source got id %d, at or below a removed provider's %d", y, second)
	}
}

// A read that runs out of time while saving still records why, so the save
// does not look like a provider with no channels and nothing wrong.
func TestATimedOutReadIsRecorded(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done() // a provider that never answers
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	id, err := g.r.Add(ctx, Provider{Name: "Stalled", Playlist: srv.URL + "/get.php?password=" + secret, Guide: srv.URL + "/xmltv.php?password=" + secret})
	if err != nil {
		t.Fatal(err)
	}
	src := g.source(t, id)
	if src.LastError == nil || src.GuideError == nil {
		t.Fatalf("a save whose reads timed out recorded no reason: last_error %v, guide_error %v", src.LastError, src.GuideError)
	}
	if strings.Contains(*src.LastError+*src.GuideError, secret) {
		t.Errorf("the reasons quote the link: %q %q", *src.LastError, *src.GuideError)
	}
}

// Two reads of one source never run at once (the schedule and a save).
func TestOneReadPerSourceAtATime(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	g := newRig(t)
	var now, most atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := now.Add(1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(150 * time.Millisecond)
		now.Add(-1)
		_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:-1,A\nhttps://s.example/a.m3u8\n")
	}))
	t.Cleanup(srv.Close)
	id, err := g.r.Add(ctx, Provider{Name: "A", Playlist: srv.URL + "/a.m3u"})
	if err != nil {
		t.Fatal(err)
	}
	most.Store(0)
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := g.r.Refresh(ctx, id); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if most.Load() != 1 {
		t.Errorf("%d reads of one playlist ran at once, want 1", most.Load())
	}
}

// A pull that fails is logged with ffmpeg's own words, and the stream link it
// quotes keeps only its host: a provider's stream links carry its account.
func TestAFailedPullLogsNoAccount(t *testing.T) {
	t.Parallel()
	// A stand-in ffmpeg that fails the way the real one does, naming its input.
	ff := filepath.Join(t.TempDir(), "ffmpeg")
	script := "#!/bin/sh\nwhile [ \"$#\" -gt 0 ] && [ \"$1\" != \"-i\" ]; do shift; done\n" +
		"echo \"$2: Server returned 403 Forbidden (access denied)\" >&2\nexit 1\n"
	if err := os.WriteFile(ff, []byte(script), 0o755); err != nil { //nolint:gosec // a test script that must run
		t.Fatal(err)
	}
	var logs bytes.Buffer
	lw := &lockedWriter{w: &logs}
	s := &Streams{FFmpeg: ff, Root: t.TempDir(), Log: slog.New(slog.NewTextHandler(lw, nil)), Ready: 5 * time.Second}
	t.Cleanup(s.Close)
	link := "http://127.0.0.1:9/live/user/" + secret + "/1.ts"
	if _, err := s.Watch(context.Background(), WatchRequest{Channel: 1, Source: 1, URL: link, Playlist: "/config/a.m3u", Viewer: "v"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		lw.mu.Lock()
		out := logs.String()
		lw.mu.Unlock()
		if strings.Contains(out, "live stream ended") {
			if strings.Contains(out, secret) {
				t.Errorf("the log quotes the stream's account: %s", out)
			}
			if !strings.Contains(out, "http://127.0.0.1:9/…") || !strings.Contains(out, "403 Forbidden") {
				t.Errorf("the log lost ffmpeg's reason or the host: %s", out)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no log line for the failed pull: %s", out)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A restart with vcrx.yaml unchanged leaves its sources exactly as they were,
// guide programmes included; a guide taken out of the file takes them.
func TestARestartKeepsAnUnchangedGuide(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p := newFakeProvider(t)
	spec := SourceSpec{Name: "Harbor", Location: p.playlistURL(), Guide: p.guideURL(), MaxStreams: 1}
	g := newRig(t, spec)
	id := g.r.ids["Harbor"]
	if err := g.r.ReadNow(ctx, id); err != nil {
		t.Fatal(err)
	}
	before := g.source(t, id)
	if g.programs(t) != 1 {
		t.Fatalf("%d programmes, want 1", g.programs(t))
	}
	g.restart(t, spec)
	if after := g.source(t, id); g.programs(t) != 1 || asJSON(t, after) != asJSON(t, before) {
		t.Errorf("a restart with the same vcrx.yaml changed the source: %d programmes, %s, was %s", g.programs(t), asJSON(t, after), asJSON(t, before))
	}
	spec.Guide = ""
	g.restart(t, spec)
	if n, src := g.programs(t), g.source(t, id); n != 0 || src.HasGuide || src.ProgramCount != 0 {
		t.Errorf("after vcrx.yaml dropped the guide: %d programmes, %+v", n, src)
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A save that commits and then waits its turn to reload past the request's
// deadline still publishes: the limit in memory is the saved one, and the
// edit does not report a failure it did not have.
func TestASaveIsPublishedAfterTheRequestDeadline(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	file := filepath.Join(g.config, "a.m3u")
	if err := os.WriteFile(file, []byte("#EXTM3U\n#EXTINF:-1,A\nhttps://s.example/a.m3u8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id, err := g.r.Add(context.Background(), Provider{Name: "A", Playlist: file, MaxStreams: 1})
	if err != nil {
		t.Fatal(err)
	}
	g.r.reloadMu.Lock() // another save's reload, slow
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	nine := 9
	done := make(chan error, 1)
	go func() { done <- g.r.Edit(ctx, id, ProviderEdit{MaxStreams: &nine}) }()
	// Once the edit has committed (it is then waiting on reloadMu), the
	// request ends: on a loaded machine the commit alone may take a while.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var limit int
		if err := g.s.DB.QueryRow(`SELECT max_streams FROM live_sources WHERE id = ?`, id).Scan(&limit); err != nil {
			g.r.reloadMu.Unlock()
			t.Fatal(err)
		}
		if limit == 9 {
			break
		}
		if time.Now().After(deadline) {
			g.r.reloadMu.Unlock()
			t.Fatal("the edit never committed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	g.r.reloadMu.Unlock()
	if err := <-done; err != nil {
		t.Errorf("the edit was saved but reported %v", err)
	}
	if g.r.SourceMax(id) != 9 || g.source(t, id).MaxStreams != 9 {
		t.Errorf("after the edit: limit %d in memory, %d saved, want 9 and 9", g.r.SourceMax(id), g.source(t, id).MaxStreams)
	}
}
