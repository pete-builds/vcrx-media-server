package dlna

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPickIfaces(t *testing.T) {
	t.Parallel()
	up := net.FlagUp | net.FlagMulticast | net.FlagBroadcast
	p := netip.MustParsePrefix
	// Addresses are the repo's documentation values (scripts/check-private.sh);
	// a prefix is built from an address and a length so no real subnet is named.
	pf := func(a string, bits int) netip.Prefix { return netip.PrefixFrom(netip.MustParseAddr(a), bits) }
	all := []osIface{
		{Name: "lo", Flags: net.FlagUp | net.FlagLoopback | net.FlagMulticast, Addrs: []netip.Prefix{p("127.0.0.1/8"), p("::1/128")}},
		{Name: "eno1", Index: 2, Flags: up, Addrs: []netip.Prefix{pf("192.168.1.20", 24), p("fe80::1/64")}},
		{Name: "docker0", Flags: up, Addrs: []netip.Prefix{pf("172.16.0.1", 16)}},
		{Name: "br-1a2b3c", Flags: up, Addrs: []netip.Prefix{pf("192.168.16.1", 20)}},
		{Name: "veth12ab", Flags: up, Addrs: []netip.Prefix{pf("192.168.16.5", 20)}},
		{Name: "incusbr0", Flags: up, Addrs: []netip.Prefix{pf("10.9.9.9", 24)}},
		{Name: "virbr0", Flags: up, Addrs: []netip.Prefix{pf("192.168.0.1", 24)}},
		{Name: "tailscale0", Flags: net.FlagUp | net.FlagPointToPoint | net.FlagMulticast, Addrs: []netip.Prefix{pf("100.101.102.103", 32)}},
		{Name: "wlan0", Flags: net.FlagMulticast, Addrs: []netip.Prefix{pf("192.168.1.9", 24)}},         // down
		{Name: "eth1", Flags: up, Addrs: []netip.Prefix{p("203.0.113.5/24")}},                           // public
		{Name: "eth2", Flags: net.FlagUp | net.FlagBroadcast, Addrs: []netip.Prefix{pf("10.0.0.5", 8)}}, // no multicast
		{Name: "eth3", Flags: up, Addrs: []netip.Prefix{pf("100.64.0.1", 10)}},                          // CGNAT, Tailscale's range
	}
	got, err := pickIfaces(all, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []Iface{{Name: "eno1", Index: 2, Addr: netip.MustParseAddr("192.168.1.20"), Prefix: p("192.168.1.0/24")}}
	if !sameIfaces(got, want) {
		t.Fatalf("auto pick = %+v, want only eno1", got)
	}

	// The override uses only the named interfaces, still only private IPv4.
	got, err = pickIfaces(all, []string{"incusbr0"})
	if err != nil || len(got) != 1 || got[0].Name != "incusbr0" {
		t.Fatalf("override incusbr0 = %+v, %v", got, err)
	}
	if _, err := pickIfaces(all, []string{"eth1"}); err == nil {
		t.Fatal("eth1 has only a public address, yet was picked")
	}
	if _, err := pickIfaces(all, []string{"tailscale0"}); err == nil {
		t.Fatal("tailscale0 was picked by name; its 100.64/10 address must never be")
	}
	if _, err := pickIfaces(all, []string{"lo"}); err == nil {
		t.Fatal("loopback was picked by name")
	}
	if _, err := pickIfaces(all, []string{"eno1", "nope"}); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("a missing interface name: %v", err)
	}
	if _, err := pickIfaces(all[2:4], nil); !errors.Is(err, errNoIface) {
		t.Fatalf("only Docker bridges: %v, want errNoIface", err)
	}
}

func TestClientAllowed(t *testing.T) {
	t.Parallel()
	ifaces := []Iface{{Name: "eno1", Addr: netip.MustParseAddr("192.168.1.20"), Prefix: netip.MustParsePrefix("192.168.1.0/24")}}
	for addr, want := range map[string]bool{
		"192.168.1.50":           true,
		"::ffff:192.168.1.50":    true,
		"192.168.1.1":            true,
		"192.168.1.254":          true,
		"192.168.1.0":            false, // the subnet's own address
		"192.168.1.255":          false, // its broadcast address: one reply would reach every device
		"255.255.255.255":        false,
		"192.168.0.50":           false, // another subnet
		"10.0.0.5":               false,
		"127.0.0.1":              false, // Caddy on the same host proxies from here
		"100.101.102.103":        false, // Tailscale
		"::1":                    false,
		"fd7a:115c:a1e0::1":      false, // Tailscale IPv6
		"fe80::1":                false,
		"0.0.0.0":                false,
		"239.255.255.250":        false,
		"8.8.8.8":                false,
		"::ffff:100.101.102.103": false,
	} {
		if got := clientAllowed(ifaces, netip.MustParseAddr(addr), false); got != want {
			t.Errorf("clientAllowed(%s) = %v, want %v", addr, got, want)
		}
	}
	// A /31 (point to point, RFC 3021) and a /32 have no network or
	// broadcast address: both of their addresses are peers.
	for _, c := range []struct {
		prefix string
		bits   int
		peer   string
	}{{"192.168.1.20", 31, "192.168.1.21"}, {"192.168.1.20", 31, "192.168.1.20"}, {"192.168.1.20", 32, "192.168.1.20"}} {
		small := []Iface{{Prefix: netip.PrefixFrom(netip.MustParseAddr(c.prefix), c.bits).Masked()}}
		if !clientAllowed(small, netip.MustParseAddr(c.peer), false) {
			t.Errorf("%s under /%d refused", c.peer, c.bits)
		}
	}
	// /30 still has both: .20 is the network, .23 the broadcast.
	thirty := []Iface{{Prefix: netip.PrefixFrom(netip.MustParseAddr("192.168.1.20"), 30)}}
	for addr, want := range map[string]bool{"192.168.1.20": false, "192.168.1.21": true, "192.168.1.22": true, "192.168.1.23": false} {
		if got := clientAllowed(thirty, netip.MustParseAddr(addr), false); got != want {
			t.Errorf("%s under /30: %v, want %v", addr, got, want)
		}
	}
	// Even a chosen interface whose subnet covers loopback or Tailscale
	// never lets those in.
	odd := []Iface{{Prefix: netip.MustParsePrefix("0.0.0.0/0")}}
	for _, a := range []string{"127.0.0.1", "100.101.102.103"} {
		if clientAllowed(odd, netip.MustParseAddr(a), false) {
			t.Errorf("%s allowed under 0.0.0.0/0", a)
		}
	}
}

// Anyone outside the chosen subnet, loopback included, is refused before any
// route runs; so is a Host that is a name (DNS rebinding); and everything is
// refused while DLNA is off.
func TestGuard(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, from := range []string{"192.168.0.9:5000", "127.0.0.1:5000", "100.101.102.103:5000", "[::1]:5000", "[fd7a:115c:a1e0::1]:5000", "10.0.0.5:5000", "192.168.1.255:5000"} {
		if w := f.do("GET", descPath, from, "", nil); w.Code != http.StatusForbidden {
			t.Errorf("device.xml from %s: %d, want 403", from, w.Code)
		}
		if w := f.do("GET", "/dlna/media/v"+strconv.Itoa(movieVersion)+".mkv", from, "", nil); w.Code != http.StatusForbidden {
			t.Errorf("media from %s: %d, want 403", from, w.Code)
		}
	}
	w := f.do("GET", descPath, f.home, "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<UDN>uuid:"+f.s.uuid+"</UDN>") {
		t.Fatalf("device.xml from the LAN: %d %s", w.Code, w.Body.String())
	}
	// The friendly name is escaped, not injected.
	if !strings.Contains(w.Body.String(), "<friendlyName>Den &lt;VCRX&gt; &amp; Co</friendlyName>") {
		t.Errorf("friendly name not escaped: %s", w.Body.String())
	}
	req := httptest.NewRequest("GET", "http://rebind.example:3751"+descPath, nil)
	req.RemoteAddr = f.home
	rec := httptest.NewRecorder()
	f.s.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("Host rebind.example: %d, want 400", rec.Code)
	}
	f.s.on.Store(false)
	if w := f.do("GET", descPath, f.home, "", nil); w.Code != http.StatusForbidden {
		t.Errorf("DLNA off: %d, want 403", w.Code)
	}
}

func TestBrowseTree(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := f.browse("0", "BrowseDirectChildren", 0, 0)
	if root.fault != 0 || !slices.Equal(ids(root.containers), []string{"l5", "l1", "l4", "l3"}) || root.tota != 4 || root.returned != 4 {
		t.Fatalf("root = %v (total %d, returned %d, fault %d), want the four shared libraries by name, never Private",
			ids(root.containers), root.tota, root.returned, root.fault)
	}
	for _, c := range root.containers {
		if c.Count != 1 {
			t.Errorf("library %s childCount %d, want 1", c.Title, c.Count)
		}
	}
	// Paging: TotalMatches stays the whole count.
	pg := f.browse("0", "BrowseDirectChildren", 1, 2)
	if !slices.Equal(ids(pg.containers), []string{"l1", "l4"}) || pg.returned != 2 || pg.tota != 4 {
		t.Fatalf("page 1+2 = %v returned %d total %d", ids(pg.containers), pg.returned, pg.tota)
	}
	if past := f.browse("0", "BrowseDirectChildren", 9, 2); past.returned != 0 || past.tota != 4 || past.fault != 0 {
		t.Fatalf("past the end: returned %d total %d fault %d", past.returned, past.tota, past.fault)
	}

	movies := f.browse("l1", "BrowseDirectChildren", 0, 0)
	if len(movies.items) != 1 || movies.items[0].Title != "Harbor Lights" || movies.items[0].Class != "object.item.videoItem.movie" {
		t.Fatalf("Movies = %+v", movies.items)
	}
	m := movies.items[0]
	if len(m.Res) != 2 {
		t.Fatalf("Harbor Lights has %d res, want one per version", len(m.Res))
	}
	if m.Res[0].URL != "http://192.168.1.10:3751/dlna/media/v100.mkv" || m.Res[0].Size != 256 || m.Res[0].Duration != "1:02:03.004" ||
		m.Res[0].Resolution != "1280x720" || !strings.HasPrefix(m.Res[0].ProtocolInfo, "http-get:*:video/x-matroska:DLNA.ORG_OP=01") {
		t.Errorf("res = %+v", m.Res[0])
	}
	if !strings.HasPrefix(m.Res[1].ProtocolInfo, "http-get:*:video/mp4:") {
		t.Errorf("second version = %+v", m.Res[1])
	}
	if m.ArtURI != "http://192.168.1.10:3751/dlna/art/i10.jpg" {
		t.Errorf("albumArtURI = %q", m.ArtURI)
	}

	tv := f.browse("l3", "BrowseDirectChildren", 0, 0)
	if !slices.Equal(ids(tv.containers), []string{"i30"}) || tv.containers[0].Count != 1 {
		t.Fatalf("TV = %+v", tv.containers)
	}
	seasons := f.browse("i30", "BrowseDirectChildren", 0, 0)
	if !slices.Equal(ids(seasons.containers), []string{"i31"}) || seasons.containers[0].Count != 2 || seasons.containers[0].Parent != "i30" {
		t.Fatalf("seasons = %+v", seasons.containers)
	}
	eps := f.browse("i31", "BrowseDirectChildren", 0, 0)
	if !slices.Equal(ids(eps.items), []string{"i32", "i33"}) || eps.items[0].Title != "1. Pilot" || eps.items[0].Parent != "i31" {
		t.Fatalf("episodes = %+v", eps.items)
	}
	if eps.items[0].ArtURI != "http://192.168.1.10:3751/dlna/art/i30.jpg" {
		t.Errorf("an episode borrows its show's poster: %q", eps.items[0].ArtURI)
	}

	artists := f.browse("l4", "BrowseDirectChildren", 0, 0)
	if !slices.Equal(ids(artists.containers), []string{"a40"}) {
		t.Fatalf("artists = %v", ids(artists.containers))
	}
	albums := f.browse("a40", "BrowseDirectChildren", 0, 0)
	if !slices.Equal(ids(albums.containers), []string{"b41"}) || albums.containers[0].Count != 2 {
		t.Fatalf("albums = %+v", albums.containers)
	}
	tracks := f.browse("b41", "BrowseDirectChildren", 0, 0)
	if !slices.Equal(ids(tracks.items), []string{"t42", "t43"}) || tracks.items[0].Res[0].URL != "http://192.168.1.10:3751/dlna/media/t42.flac" ||
		!strings.Contains(tracks.items[0].Res[0].ProtocolInfo, ":audio/x-flac:") || tracks.items[0].Class != "object.item.audioItem.musicTrack" {
		t.Fatalf("tracks = %+v", tracks.items)
	}

	books := f.browse("l5", "BrowseDirectChildren", 0, 0)
	if !slices.Equal(ids(books.containers), []string{"k50"}) || books.containers[0].Count != 2 {
		t.Fatalf("books = %+v", books.containers)
	}
	parts := f.browse("k50", "BrowseDirectChildren", 0, 1)
	if !slices.Equal(ids(parts.items), []string{"f51"}) || parts.tota != 2 || parts.items[0].Class != "object.item.audioItem.audioBook" {
		t.Fatalf("book parts page = %+v total %d", parts.items, parts.tota)
	}

	// BrowseMetadata returns the object itself, with its parent.
	md := f.browse("t43", "BrowseMetadata", 0, 0)
	if len(md.items) != 1 || md.items[0].ID != "t43" || md.items[0].Parent != "b41" || md.tota != 1 {
		t.Fatalf("metadata t43 = %+v", md)
	}
	if md := f.browse("0", "BrowseMetadata", 0, 0); len(md.containers) != 1 || md.containers[0].Parent != "-1" || md.containers[0].Count != 4 {
		t.Fatalf("metadata 0 = %+v", md.containers)
	}
	// Children of an item is not a container.
	if r := f.browse("t43", "BrowseDirectChildren", 0, 0); r.fault != 710 {
		t.Errorf("children of a track: fault %d, want 710", r.fault)
	}
}

// Nothing in an unticked library is listed, found by id, streamed or drawn,
// and unticking takes effect on the very next request.
func TestUnsharedLibrariesNeverReachable(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	mediaURL := func(v int) string { return "/dlna/media/v" + strconv.Itoa(v) + ".mkv" }
	// Control: the shared movie streams, so a 404 below means refused.
	if w := f.do("GET", mediaURL(movieVersion), f.home, "", nil); w.Code != http.StatusOK {
		t.Fatalf("shared version: %d", w.Code)
	}
	for _, id := range []string{"l2", "i20"} {
		for _, flag := range []string{"BrowseMetadata", "BrowseDirectChildren"} {
			if r := f.browse(id, flag, 0, 0); r.fault != 701 || len(r.items)+len(r.containers) != 0 {
				t.Errorf("%s %s on Private: fault %d, %d objects; want 701 and nothing", flag, id, r.fault, len(r.items)+len(r.containers))
			}
		}
	}
	if w := f.do("GET", mediaURL(privateVer), f.home, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("Private's version by id: %d, want 404", w.Code)
	}
	if w := f.do("GET", "/dlna/art/i20.jpg", f.home, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("Private's poster: %d, want 404", w.Code)
	}

	// Music and audiobooks too: every kind of id in an unticked library is
	// unknown to Browse, and its files and covers are not found. The same
	// ids' shared counterparts work, so each refusal is the fence.
	for _, c := range []struct{ hidden, shared string }{
		{"l6", "l4"}, {"l7", "l5"},
		{oid('a', privArtist), oid('a', artistID)}, {oid('b', privAlbum), oid('b', albumID)}, {oid('t', privTrack), oid('t', track1)},
		{oid('k', privBook), oid('k', bookID)}, {oid('f', privBookFile), oid('f', bookFile1)},
	} {
		if r := f.browse(c.shared, "BrowseMetadata", 0, 0); r.fault != 0 || len(r.items)+len(r.containers) != 1 {
			t.Errorf("control: shared %s: fault %d", c.shared, r.fault)
		}
		for _, flag := range []string{"BrowseMetadata", "BrowseDirectChildren"} {
			if r := f.browse(c.hidden, flag, 0, 0); r.fault != 701 || len(r.items)+len(r.containers) != 0 {
				t.Errorf("%s %s in an unticked library: fault %d, %d objects; want 701 and nothing", flag, c.hidden, r.fault, len(r.items)+len(r.containers))
			}
		}
	}
	for _, c := range []struct{ hidden, shared string }{
		{"/dlna/media/t" + strconv.Itoa(privTrack) + ".flac", "/dlna/media/t" + strconv.Itoa(track1) + ".flac"},
		{"/dlna/media/f" + strconv.Itoa(privBookFile) + ".m4b", "/dlna/media/f" + strconv.Itoa(bookFile1) + ".m4b"},
		{"/dlna/art/b" + strconv.Itoa(privAlbum) + ".jpg", "/dlna/art/b" + strconv.Itoa(albumID) + ".jpg"},
		{"/dlna/art/k" + strconv.Itoa(privBook) + ".jpg", "/dlna/art/k" + strconv.Itoa(bookID) + ".jpg"},
	} {
		if w := f.do("GET", c.shared, f.home, "", nil); w.Code != http.StatusOK {
			t.Errorf("control: %s: %d", c.shared, w.Code)
		}
		if w := f.do("GET", c.hidden, f.home, "", nil); w.Code != http.StatusNotFound {
			t.Errorf("%s in an unticked library: %d, want 404", c.hidden, w.Code)
		}
	}

	// Untick Movies: gone from the root, its ids, its file and its poster.
	f.share(libTV, libMusic, libBooks)
	if r := f.browse("0", "BrowseDirectChildren", 0, 0); slices.Contains(ids(r.containers), "l1") || r.tota != 3 {
		t.Errorf("root after unticking Movies: %v total %d", ids(r.containers), r.tota)
	}
	if r := f.browse("i10", "BrowseMetadata", 0, 0); r.fault != 701 {
		t.Errorf("Harbor Lights after unticking: fault %d", r.fault)
	}
	if w := f.do("GET", mediaURL(movieVersion), f.home, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("Harbor Lights' file after unticking: %d, want 404", w.Code)
	}
	if w := f.do("GET", "/dlna/art/i10.jpg", f.home, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("Harbor Lights' poster after unticking: %d, want 404", w.Code)
	}
	// Ids of one kind never reach another kind's table: a track id as a
	// version, a file id as a track.
	for _, u := range []string{"/dlna/media/v" + strconv.Itoa(track1), "/dlna/media/t" + strconv.Itoa(bookFile1), "/dlna/media/f" + strconv.Itoa(ep1Version)} {
		if w := f.do("GET", u, f.home, "", nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", u, w.Code)
		}
	}
}

func TestObjectIDsCannotReachPaths(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	hostile := []string{"", "-1", "../../etc/passwd", "/etc/passwd", "i10/../20", "i010", "i-10", "i10 ", " i10", "i1e1", "i0x1",
		"i99999999999999999999", "l1;DROP TABLE items", "x10", "i", "%2e%2e%2fi10", "i10\x00", "I10", "0 ", "00"}
	for _, id := range hostile {
		if _, _, ok := parseObjectID(id); ok {
			t.Errorf("parseObjectID(%q) accepted", id)
		}
		for _, flag := range []string{"BrowseMetadata", "BrowseDirectChildren"} {
			body := browseBody(esc(id), flag, 0, 0)
			r := parseBrowse(t, f.do("POST", "/dlna/control/cds", f.home, body, browseAction))
			if r.fault != 701 {
				t.Errorf("%s %q: fault %d, want 701", flag, id, r.fault)
			}
		}
	}
	for _, raw := range []string{"..%2f..%2fetc%2fpasswd", "v100.mkv%2f..%2f..%2fx", "v100..mkv", "v100.", "v100.mkv.mkv", "v100.MKV", "v100.a/b",
		"Harbor%20Lights%20(2001).mkv", "v0100.mkv", "i10.mkv", "l1.mkv"} {
		if w := f.do("GET", "/dlna/media/"+raw, f.home, "", nil); w.Code != http.StatusNotFound {
			t.Errorf("/dlna/media/%s: %d, want 404", raw, w.Code)
		}
	}
	for _, id := range []string{"v100", "t42", "f51", "v100.mkv", "t42.flac", "v100.x"} {
		if _, _, ok := mediaID(id); !ok {
			t.Errorf("mediaID(%q) refused a good id", id)
		}
	}
}

func TestStreamRangeAndHeaders(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	w := f.do("GET", "/dlna/media/v100.mkv", f.home, "", map[string]string{"Range": "bytes=10-19", "getcontentFeatures.dlna.org": "1"})
	if w.Code != http.StatusPartialContent || w.Body.String() != string(fileBytes[10:20]) {
		t.Fatalf("range: %d %q", w.Code, w.Body.Bytes())
	}
	h := w.Header()
	if h.Get("Content-Type") != "video/x-matroska" || h.Get("Content-Range") != "bytes 10-19/256" || h.Get("Accept-Ranges") != "bytes" ||
		!strings.HasPrefix(raw(h, "contentFeatures.dlna.org"), "DLNA.ORG_OP=01;DLNA.ORG_CI=0") || raw(h, "transferMode.dlna.org") != "Streaming" {
		t.Errorf("headers = %v", h)
	}
	head := f.do("HEAD", "/dlna/media/t42.flac", f.home, "", nil)
	if head.Code != http.StatusOK || head.Header().Get("Content-Length") != "256" || head.Header().Get("Content-Type") != "audio/x-flac" || head.Body.Len() != 0 {
		t.Errorf("HEAD track: %d %v", head.Code, head.Header())
	}
	if b := f.do("GET", "/dlna/media/f52", f.home, "", nil); b.Code != http.StatusOK || b.Header().Get("Content-Type") != "audio/mp4" || b.Body.Len() != 256 {
		t.Errorf("book part: %d %v", b.Code, b.Header())
	}
	// A missing file is 404, not a crash or a listing.
	if _, err := f.db.Exec(`UPDATE media_versions SET missing_since = 1 WHERE id = ?`, movieVersion2); err != nil {
		t.Fatal(err)
	}
	if w := f.do("GET", "/dlna/media/v101.mp4", f.home, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("missing version: %d", w.Code)
	}
}

func TestSOAPIsBounded(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ok := browseBody("0", "BrowseDirectChildren", 0, 0)
	if r := parseBrowse(t, f.do("POST", "/dlna/control/cds", f.home, ok, browseAction)); r.fault != 0 || r.tota != 4 {
		t.Fatalf("control: a plain Browse fails (%d)", r.fault)
	}
	laughs := `<?xml version="1.0"?><!DOCTYPE lolz [<!ENTITY lol "lol"><!ENTITY lol2 "&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;">` +
		`<!ENTITY lol3 "&lol2;&lol2;&lol2;&lol2;&lol2;&lol2;&lol2;&lol2;&lol2;&lol2;">]>`
	envelope := func(inner string) string {
		return `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:Browse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1">` +
			inner + `<BrowseFlag>BrowseDirectChildren</BrowseFlag><StartingIndex>0</StartingIndex><RequestedCount>0</RequestedCount></u:Browse></s:Body></s:Envelope>`
	}
	cases := map[string]string{
		"entity expansion": laughs + envelope(`<ObjectID>&lol3;</ObjectID>`),
		// A DOCTYPE is refused even when nothing uses what it declares.
		"unused doctype":  `<?xml version="1.0"?><!DOCTYPE x [<!ENTITY a "0">]>` + envelope(`<ObjectID>0</ObjectID>`),
		"external entity": `<?xml version="1.0"?><!DOCTYPE x [<!ENTITY ext SYSTEM "file:///etc/passwd">]>` + envelope(`<ObjectID>&ext;</ObjectID>`),
		"undeclared":      envelope(`<ObjectID>&nope;</ObjectID>`),
		"too big":         envelope(`<ObjectID>0</ObjectID><Filter>` + strings.Repeat("a", maxSOAPBody) + `</Filter>`),
		"long argument":   envelope(`<ObjectID>0</ObjectID><Filter>` + strings.Repeat("a", maxArgLen+1) + `</Filter>`),
		"too deep":        envelope(`<ObjectID>0</ObjectID><a><b><c><d><e>x</e></d></c></b></a>`),
		"too many args": envelope(`<ObjectID>0</ObjectID>` + func() string {
			var b strings.Builder
			for i := range maxSOAPArgs {
				fmt.Fprintf(&b, "<A%d>1</A%d>", i, i)
			}
			return b.String()
		}()),
		"not xml":          "BrowseDirectChildren 0",
		"unclosed":         strings.TrimSuffix(envelope(`<ObjectID>0</ObjectID>`), "</s:Envelope>"),
		"processing instr": `<?evil x?>` + envelope(`<ObjectID>0</ObjectID>`),
		"wrong action":     strings.ReplaceAll(envelope(`<ObjectID>0</ObjectID>`), "u:Browse", "u:Search"),
	}
	for name, body := range cases {
		start := time.Now()
		r := parseBrowse(t, f.do("POST", "/dlna/control/cds", f.home, body, browseAction))
		if r.fault != 401 || r.status != http.StatusInternalServerError || len(r.containers) != 0 {
			t.Errorf("%s: fault %d status %d, want a 401 fault", name, r.fault, r.status)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s took %v", name, d)
		}
	}
	// SOAPACTION must name this service and the action in the body.
	for _, h := range []string{"", `"urn:schemas-upnp-org:service:ConnectionManager:1#Browse"`, `"urn:schemas-upnp-org:service:ContentDirectory:1#Search"`, "junk"} {
		r := parseBrowse(t, f.do("POST", "/dlna/control/cds", f.home, ok, map[string]string{"SOAPACTION": h}))
		if r.fault != 401 {
			t.Errorf("SOAPACTION %q: fault %d, want 401", h, r.fault)
		}
	}
	if r := f.browse("0", "Sideways", 0, 0); r.fault != 402 {
		t.Errorf("bad BrowseFlag: fault %d, want 402", r.fault)
	}
}

func TestConnectionManagerAndRegistrar(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	call := func(svc, typ, action, args string) string {
		body := `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:` + action + ` xmlns:u="` + typ + `">` +
			args + `</u:` + action + `></s:Body></s:Envelope>`
		return f.do("POST", "/dlna/control/"+svc, f.home, body, map[string]string{"SOAPACTION": `"` + typ + "#" + action + `"`}).Body.String()
	}
	if b := call("cms", cmsType, "GetProtocolInfo", ""); !strings.Contains(b, "http-get:*:video/x-matroska:DLNA.ORG_OP=01") || !strings.Contains(b, "audio/mpeg") {
		t.Errorf("GetProtocolInfo = %s", b)
	}
	if b := call("cms", cmsType, "GetCurrentConnectionInfo", "<ConnectionID>0</ConnectionID>"); !strings.Contains(b, "<Status>OK</Status>") {
		t.Errorf("GetCurrentConnectionInfo 0 = %s", b)
	}
	if b := call("cms", cmsType, "GetCurrentConnectionInfo", "<ConnectionID>7</ConnectionID>"); !strings.Contains(b, "<errorCode>706</errorCode>") {
		t.Errorf("GetCurrentConnectionInfo 7 = %s", b)
	}
	if b := call("mrr", mrrType, "IsAuthorized", "<DeviceID></DeviceID>"); !strings.Contains(b, "<Result>1</Result>") {
		t.Errorf("IsAuthorized = %s", b)
	}
	if b := call("cds", cdsType, "GetSystemUpdateID", ""); !strings.Contains(b, "<Id>1</Id>") {
		t.Errorf("GetSystemUpdateID = %s", b)
	}
	for _, svc := range []string{"cds", "cms", "mrr"} {
		if w := f.do("GET", "/dlna/scpd/"+svc, f.home, "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<actionList>") {
			t.Errorf("scpd %s: %d", svc, w.Code)
		}
	}
	if w := f.do("GET", "/dlna/icon/64.png", f.home, "", nil); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" {
		t.Errorf("icon: %d", w.Code)
	}
}

// Subscriptions are accepted so clients are content; no event is ever sent.
func TestSubscribe(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	w := f.do("SUBSCRIBE", "/dlna/event/cds", f.home, "", map[string]string{"NT": "upnp:event", "CALLBACK": "<http://192.168.1.50:5000/ev>", "TIMEOUT": "Second-300"})
	sid := raw(w.Header(), "SID")
	if w.Code != http.StatusOK || !strings.HasPrefix(sid, "uuid:") || raw(w.Header(), "TIMEOUT") != "Second-1800" {
		t.Fatalf("subscribe: %d %v", w.Code, w.Header())
	}
	if w := f.do("SUBSCRIBE", "/dlna/event/cds", f.home, "", map[string]string{"SID": sid}); w.Code != http.StatusOK || raw(w.Header(), "SID") != sid {
		t.Errorf("renew: %d", w.Code)
	}
	if w := f.do("SUBSCRIBE", "/dlna/event/cds", f.home, "", map[string]string{"SID": "uuid:nope"}); w.Code != http.StatusPreconditionFailed {
		t.Errorf("renew unknown: %d", w.Code)
	}
	if w := f.do("SUBSCRIBE", "/dlna/event/cds", f.home, "", map[string]string{"NT": "upnp:event"}); w.Code != http.StatusPreconditionFailed {
		t.Errorf("no callback: %d", w.Code)
	}
	if w := f.do("UNSUBSCRIBE", "/dlna/event/cds", f.home, "", map[string]string{"SID": sid}); w.Code != http.StatusOK {
		t.Errorf("unsubscribe: %d", w.Code)
	}
	if w := f.do("UNSUBSCRIBE", "/dlna/event/cds", f.home, "", map[string]string{"SID": sid}); w.Code != http.StatusPreconditionFailed {
		t.Errorf("unsubscribe twice: %d", w.Code)
	}
}

func TestMatchST(t *testing.T) {
	t.Parallel()
	u := "4d696e69-444c-164e-9d41-b827eb96c6c2"
	for st, want := range map[string][]string{
		"ssdp:all":                   {"upnp:rootdevice", "uuid:" + u, deviceType, cdsType, cmsType, mrrType},
		"upnp:rootdevice":            {"upnp:rootdevice"},
		"uuid:" + u:                  {"uuid:" + u},
		"uuid:" + strings.ToUpper(u): {"uuid:" + u},
		deviceType:                   {deviceType},
		cdsType:                      {cdsType},
		cmsType:                      {cmsType},
		"urn:schemas-upnp-org:device:MediaServer:2":   nil,
		"urn:schemas-upnp-org:device:MediaRenderer:1": nil,
		"uuid:00000000-0000-0000-0000-000000000000":   nil,
		"": nil,
	} {
		var got []string
		for _, tg := range matchST(u, st) {
			got = append(got, tg.nt)
			if tg.usn != "uuid:"+u && tg.usn != "uuid:"+u+"::"+tg.nt {
				t.Errorf("%s: USN %q", st, tg.usn)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("matchST(%q) = %v, want %v", st, got, want)
		}
	}
}

func TestParseMSearch(t *testing.T) {
	t.Parallel()
	msg := func(lines ...string) []byte { return []byte(strings.Join(lines, "\r\n") + "\r\n\r\n") }
	st, mx, ok := parseMSearch(msg("M-SEARCH * HTTP/1.1", "HOST: 239.255.255.250:1900", `MAN: "ssdp:discover"`, "MX: 3", "ST: ssdp:all"))
	if !ok || st != "ssdp:all" || mx != 3 {
		t.Fatalf("good search: %q %d %v", st, mx, ok)
	}
	if _, mx, ok := parseMSearch(msg("M-SEARCH * HTTP/1.1", `MAN: "ssdp:discover"`, "ST: upnp:rootdevice")); !ok || mx != -1 {
		t.Errorf("unicast search without MX: %d %v", mx, ok)
	}
	for name, b := range map[string][]byte{
		"no MAN":    msg("M-SEARCH * HTTP/1.1", "MX: 1", "ST: ssdp:all"),
		"wrong MAN": msg("M-SEARCH * HTTP/1.1", `MAN: "ssdp:alive"`, "MX: 1", "ST: ssdp:all"),
		"no ST":     msg("M-SEARCH * HTTP/1.1", `MAN: "ssdp:discover"`, "MX: 1"),
		"bad MX":    msg("M-SEARCH * HTTP/1.1", `MAN: "ssdp:discover"`, "MX: soon", "ST: ssdp:all"),
		"NOTIFY":    msg("NOTIFY * HTTP/1.1", "NT: upnp:rootdevice", "NTS: ssdp:alive"),
		"a path":    msg("M-SEARCH /x HTTP/1.1", `MAN: "ssdp:discover"`, "ST: ssdp:all"),
		"junk":      []byte("\x00\x01M-SEARCH"),
	} {
		if _, _, ok := parseMSearch(b); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

// raw reads a header by its exact spelling: DLNA clients may match the case
// of contentFeatures.dlna.org and SID, so it must go out as written.
func raw(h http.Header, k string) string {
	if v := h[k]; len(v) == 1 {
		return v[0]
	}
	return ""
}
