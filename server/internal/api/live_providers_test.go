package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/pete-builds/vcrx-media-server/server/internal/live"
)

// providerSecret is the account password in the fake provider's links: no
// answer may ever carry it.
const providerSecret = "pr0viderpass"

// providerRig is the fixture with IPTV as main wires it: a refresher whose
// providers may name files under a config folder and the media root, one
// vcrx.yaml source, and a fake provider whose playlist and guide need the
// password in the query, as Xtream links do.
type providerRig struct {
	*fixture
	config   string
	yaml     int64
	provider *httptest.Server
	mu       sync.Mutex
	streams  []string // the stream URLs its playlist lists
}

func newProviderRig(t *testing.T) *providerRig {
	t.Helper()
	f := newFixture(t)
	g := &providerRig{fixture: f, config: t.TempDir(), streams: []string{"http://127.0.0.1:9/a.ts", "http://127.0.0.1:9/b.ts"}}
	g.provider = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("password") != providerSecret {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		g.mu.Lock()
		streams := g.streams
		g.mu.Unlock()
		switch r.URL.Path {
		case "/get.php":
			_, _ = io.WriteString(w, "#EXTM3U\n"+
				"#EXTINF:-1 tvg-id=\"bay.one\" tvg-chno=\"21\",Bay One\n"+streams[0]+"\n"+
				"#EXTINF:-1 tvg-id=\"bay.two\" tvg-chno=\"22\",Bay Two\n"+streams[1]+"\n")
		case "/xmltv.php":
			_, _ = io.WriteString(w, `<tv><channel id="bay.one"><display-name>Bay One</display-name></channel></tv>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(g.provider.Close)
	yamlList := filepath.Join(g.config, "yaml.m3u")
	if err := os.WriteFile(yamlList, []byte("#EXTM3U\n#EXTINF:-1,Yaml News\nhttps://streams.example/n.m3u8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := &live.Store{DB: f.db}
	ref := &live.Refresher{Store: store, Sources: []live.SourceSpec{{Name: "From YAML", Location: yamlList, MaxStreams: 1}},
		FileRoots: []string{g.config, filepath.Dir(f.root)}, Log: f.srv.Log}
	if err := ref.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
	ref.RefreshAll(context.Background())
	sources, _ := store.Sources(context.Background())
	g.yaml = sources[0].ID
	f.srv.Live = &Live{Store: store, Refresher: ref, LogoDir: t.TempDir()}
	return g
}

func (g *providerRig) link(path string) string {
	return g.provider.URL + path + "?username=me&password=" + providerSecret
}

// Every provider route is an admin's: signed out is 401, a friend 403.
func TestLiveProvidersAreAdminOnly(t *testing.T) {
	t.Parallel()
	g := newProviderRig(t)
	routes := [][2]string{{"GET", "/api/v1/admin/live/sources"}, {"POST", "/api/v1/admin/live/sources"},
		{"PUT", fmt.Sprintf("/api/v1/admin/live/sources/%d", g.yaml)}, {"DELETE", fmt.Sprintf("/api/v1/admin/live/sources/%d", g.yaml)}}
	body := map[string]any{"name": "Sneaky", "playlist": g.link("/get.php")}
	for _, rt := range routes {
		if r := g.do(rt[0], rt[1], "", body); r.code != http.StatusUnauthorized {
			t.Errorf("%s %s signed out: %d, want 401", rt[0], rt[1], r.code)
		}
		if r := g.do(rt[0], rt[1], g.friendTok, body); r.code != http.StatusForbidden {
			t.Errorf("%s %s as a friend: %d, want 403", rt[0], rt[1], r.code)
		}
	}
	if r := g.do("GET", "/api/v1/admin/live/sources", g.adminTok, nil); r.code != 200 || strings.Contains(string(r.body), "Sneaky") {
		t.Errorf("after the refused calls: %d %s", r.code, r.body)
	}
}

// An admin adds a provider and its channels are listed in the answer's wake,
// edits it, cannot touch vcrx.yaml's source, and removes it, its channels
// with it. No answer carries the provider's password.
func TestLiveProvidersInSettings(t *testing.T) {
	t.Parallel()
	g := newProviderRig(t)
	var bodies strings.Builder
	do := func(method, path string, body any) resp {
		t.Helper()
		r := g.do(method, path, g.adminTok, body)
		bodies.Write(r.body)
		return r
	}

	r := do("POST", "/api/v1/admin/live/sources", map[string]any{"name": "Bay IPTV", "playlist": g.link("/get.php"),
		"guide": g.link("/xmltv.php"), "max_streams": 1})
	var added live.Source
	r.json(t, &added)
	if r.code != http.StatusCreated || added.Origin != "admin" || added.ChannelCount != 2 || added.MaxStreams != 1 || added.LastError != nil ||
		added.Playlist != g.provider.URL+"/…" || added.Guide == nil || *added.Guide != g.provider.URL+"/…" {
		t.Fatalf("add: %d %s", r.code, r.body)
	}
	r = do("GET", "/api/v1/live/channels", nil)
	if !strings.Contains(string(r.body), "Bay One") || !strings.Contains(string(r.body), "Bay Two") || !strings.Contains(string(r.body), "Yaml News") {
		t.Fatalf("channels right after the add: %s", r.body)
	}

	// Listed beside vcrx.yaml's, which says where it comes from.
	r = do("GET", "/api/v1/admin/live/sources", nil)
	var list struct{ Sources []live.Source }
	r.json(t, &list)
	if len(list.Sources) != 2 || list.Sources[0].Name != "Bay IPTV" || list.Sources[1].Origin != "config" || list.Sources[1].MaxStreams != 1 {
		t.Errorf("sources: %s", r.body)
	}

	// Edit: empty links keep the stored ones; the id stays.
	r = do("PUT", fmt.Sprintf("/api/v1/admin/live/sources/%d", added.ID), map[string]any{"name": "Bay", "playlist": "", "max_streams": 2})
	var edited live.Source
	r.json(t, &edited)
	if r.code != 200 || edited.ID != added.ID || edited.Name != "Bay" || edited.MaxStreams != 2 || edited.ChannelCount != 2 || edited.Guide == nil {
		t.Errorf("edit: %d %s", r.code, r.body)
	}

	// Refused: vcrx.yaml's name, its source, a file outside the roots, a bad limit.
	for _, c := range []struct {
		method, path string
		body         any
		code         int
		want         string
	}{
		{"POST", "/api/v1/admin/live/sources", map[string]any{"name": "From YAML", "playlist": g.link("/get.php")}, 409, "name_taken"},
		{"POST", "/api/v1/admin/live/sources", map[string]any{"name": "Bay", "playlist": g.link("/get.php")}, 409, "name_taken"},
		{"PUT", fmt.Sprintf("/api/v1/admin/live/sources/%d", g.yaml), map[string]any{"max_streams": 3}, 409, "from_config"},
		{"DELETE", fmt.Sprintf("/api/v1/admin/live/sources/%d", g.yaml), nil, 409, "from_config"},
		{"POST", "/api/v1/admin/live/sources", map[string]any{"name": "Etc", "playlist": "/etc/hosts"}, 400, "under the config folder"},
		{"POST", "/api/v1/admin/live/sources", map[string]any{"name": "Rel", "playlist": "iptv/list.m3u"}, 400, "starting with /"},
		{"POST", "/api/v1/admin/live/sources", map[string]any{"name": "Many", "playlist": g.link("/get.php"), "max_streams": 65}, 400, "connection limit"},
		{"PUT", "/api/v1/admin/live/sources/99999", map[string]any{"max_streams": 1}, 404, "not_found"},
		{"DELETE", "/api/v1/admin/live/sources/99999", nil, 404, "not_found"},
	} {
		if r := do(c.method, c.path, c.body); r.code != c.code || !strings.Contains(string(r.body), c.want) {
			t.Errorf("%s %s %v: %d %s, want %d %s", c.method, c.path, c.body, r.code, r.body, c.code, c.want)
		}
	}

	// Removed: its channels go at once; vcrx.yaml's stay.
	if r := do("DELETE", fmt.Sprintf("/api/v1/admin/live/sources/%d", added.ID), nil); r.code != http.StatusNoContent {
		t.Fatalf("remove: %d %s", r.code, r.body)
	}
	r = do("GET", "/api/v1/live/channels", nil)
	if strings.Contains(string(r.body), "Bay One") || !strings.Contains(string(r.body), "Yaml News") {
		t.Errorf("channels after the remove: %s", r.body)
	}
	r = do("GET", "/api/v1/admin/live/channels", nil)
	if strings.Contains(string(r.body), "Bay One") {
		t.Errorf("the admin's channel list keeps a removed provider's channels: %s", r.body)
	}
	if strings.Contains(bodies.String(), providerSecret) || strings.Contains(bodies.String(), "get.php") {
		t.Errorf("an answer carried the provider's link: %s", bodies.String())
	}
}

// A provider's connection limit holds for its streams and a new limit holds
// for the next stream started; removing the provider stops its streams.
func TestLiveProviderLimitAndRemoveStopStreams(t *testing.T) {
	t.Parallel()
	g := newProviderRig(t)
	stream, ff := testStreamServer(t)
	g.mu.Lock()
	g.streams = []string{stream.URL + "/a.ts", stream.URL + "/b.ts"}
	g.mu.Unlock()
	g.srv.Live.Streams = testStreams(t, ff)

	r := g.do("POST", "/api/v1/admin/live/sources", g.adminTok, map[string]any{"name": "Bay", "playlist": g.link("/get.php"), "max_streams": 1})
	var added live.Source
	r.json(t, &added)
	if r.code != http.StatusCreated || added.ChannelCount != 2 {
		t.Fatalf("add: %d %s", r.code, r.body)
	}
	r = g.do("GET", "/api/v1/admin/live/channels", g.adminTok, nil)
	var chans struct{ Channels []live.Channel }
	r.json(t, &chans)
	ids := map[string]int64{}
	for _, c := range chans.Channels {
		ids[c.Name] = c.ID
	}
	one, two := ids["Bay One"], ids["Bay Two"]
	if one == 0 || two == 0 {
		t.Fatalf("channels: %s", r.body)
	}
	run := startLiveWatch(t, g.fixture, g.adminTok, one)
	if r := g.do("POST", fmt.Sprintf("/api/v1/live/channels/%d/watch", two), g.adminTok, nil); r.code != http.StatusConflict ||
		!strings.Contains(string(r.body), "streams_busy") {
		t.Fatalf("a second channel past the provider's limit of 1: %d %s", r.code, r.body)
	}
	if r := g.do("PUT", fmt.Sprintf("/api/v1/admin/live/sources/%d", added.ID), g.adminTok, map[string]any{"max_streams": 2}); r.code != 200 {
		t.Fatalf("raise the limit: %d %s", r.code, r.body)
	}
	run2 := startLiveWatch(t, g.fixture, g.adminTok, two)

	if r := g.do("DELETE", fmt.Sprintf("/api/v1/admin/live/sources/%d", added.ID), g.adminTok, nil); r.code != http.StatusNoContent {
		t.Fatalf("remove: %d %s", r.code, r.body)
	}
	for ch, rn := range map[int64]string{one: run, two: run2} {
		if r := g.do("GET", fmt.Sprintf("/api/v1/live/channels/%d/hls/%s/index.m3u8", ch, rn), g.adminTok, nil); r.code != http.StatusNotFound {
			t.Errorf("channel %d still plays after its provider was removed: %d", ch, r.code)
		}
	}
	if n := g.srv.Live.Streams.Running(); n != 0 {
		t.Errorf("%d pulls still running after the remove", n)
	}
}

// A rename onto another provider's name is a 409, not a 500; and a page left
// open on a removed provider cannot reach the one added after it, which
// never gets its id.
func TestLiveProviderNamesAndStaleIDs(t *testing.T) {
	t.Parallel()
	g := newProviderRig(t)
	add := func(name string, limit int) live.Source {
		t.Helper()
		r := g.do("POST", "/api/v1/admin/live/sources", g.adminTok, map[string]any{"name": name, "playlist": g.link("/get.php"), "max_streams": limit})
		var src live.Source
		r.json(t, &src)
		if r.code != http.StatusCreated {
			t.Fatalf("add %s: %d %s", name, r.code, r.body)
		}
		return src
	}
	first, second := add("First", 1), add("Second", 1)
	if r := g.do("PUT", fmt.Sprintf("/api/v1/admin/live/sources/%d", second.ID), g.adminTok, map[string]any{"name": "First"}); r.code != http.StatusConflict ||
		!strings.Contains(string(r.body), "name_taken") {
		t.Errorf("renaming onto another provider's name: %d %s, want 409 name_taken", r.code, r.body)
	}

	if r := g.do("DELETE", fmt.Sprintf("/api/v1/admin/live/sources/%d", second.ID), g.adminTok, nil); r.code != http.StatusNoContent {
		t.Fatalf("remove: %d %s", r.code, r.body)
	}
	third := add("Third", 3)
	if third.ID == second.ID || third.ID == first.ID {
		t.Fatalf("the new provider got a used id %d", third.ID)
	}
	stale := fmt.Sprintf("/api/v1/admin/live/sources/%d", second.ID)
	if r := g.do("PUT", stale, g.adminTok, map[string]any{"max_streams": 9}); r.code != http.StatusNotFound {
		t.Errorf("editing the removed provider's id: %d %s, want 404", r.code, r.body)
	}
	if r := g.do("DELETE", stale, g.adminTok, nil); r.code != http.StatusNotFound {
		t.Errorf("removing the removed provider's id: %d %s, want 404", r.code, r.body)
	}
	r := g.do("GET", "/api/v1/admin/live/sources", g.adminTok, nil)
	var list struct{ Sources []live.Source }
	r.json(t, &list)
	found := false
	for _, src := range list.Sources {
		if src.ID == third.ID {
			found = src.Name == "Third" && src.MaxStreams == 3
		}
	}
	if !found {
		t.Errorf("the new provider was touched: %s", r.body)
	}
}
