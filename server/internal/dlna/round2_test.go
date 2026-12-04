package dlna

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// A save that lands while the five-minute refresh is between reading the
// settings and applying them must win: the refresh may not apply what it
// read before the save.
func TestRefreshCannotUndoASave(t *testing.T) {
	l := newLive(t, true)
	a := freePort(t)
	if err := l.save(true, a); err != nil {
		t.Fatal(err)
	}
	// The interfaces change, so the refresh has something to apply.
	l.s.mu.Lock()
	l.s.pick = func() ([]Iface, error) {
		return []Iface{{Name: "lo-renamed", Addr: netip.MustParseAddr("127.0.0.1"), Prefix: netip.MustParsePrefix("127.0.0.0/8")}}, nil
	}
	var saved sync.WaitGroup
	l.s.afterRefreshLoad = func() {
		saved.Add(1)
		go func() {
			defer saved.Done()
			if err := l.save(false, a); err != nil {
				t.Error(err)
			}
		}()
		// Long enough for the save to finish, if nothing holds it back.
		time.Sleep(300 * time.Millisecond)
	}
	l.s.mu.Unlock()
	l.s.refresh(context.Background())
	saved.Wait()
	st, err := l.s.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Enabled || st.Running {
		t.Fatalf("after turning DLNA off during a refresh: enabled %v, running %v; the refresh undid the save", st.Enabled, st.Running)
	}
	if !closed(t, a) {
		t.Error("DLNA's port is still open after it was turned off")
	}
}

// New interfaces and a new port that is taken: DLNA stays where it was, on
// the old port, rather than closing it first and ending up off.
func TestPortChangeWithNewInterfacesKeepsOldOnFailure(t *testing.T) {
	l := newLive(t, true)
	a := freePort(t)
	if err := l.save(true, a); err != nil {
		t.Fatal(err)
	}
	l.s.pick = func() ([]Iface, error) {
		return []Iface{{Name: "lo-new", Addr: netip.MustParseAddr("127.0.0.1"), Prefix: netip.MustParsePrefix("127.0.0.0/8")}}, nil
	}
	taken, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	tp := taken.Addr().(*net.TCPAddr).Port
	err = l.save(true, tp)
	var ue *UnavailableError
	if !errors.As(err, &ue) || !strings.Contains(ue.Msg, "stays on port "+strconv.Itoa(a)) {
		t.Fatalf("moving to a taken port with new interfaces: %v", err)
	}
	if !answers(t, a) {
		t.Fatal("the old port stopped answering after a failed move")
	}
	// A free port with the new interfaces: the new one answers, the old
	// one closes, and Status names the new interface.
	c := freePort(t)
	if err := l.save(true, c); err != nil {
		t.Fatal(err)
	}
	if !answers(t, c) || !closed(t, a) {
		t.Errorf("after the move: new port answers %v, old port closed %v", answers(t, c), closed(t, a))
	}
	st, _ := l.s.Status(context.Background())
	if len(st.Interfaces) != 1 || st.Interfaces[0].Name != "lo-new" || st.Interfaces[0].Address != "127.0.0.1" || st.Interfaces[0].Subnet != "127.0.0.0/8" {
		t.Errorf("status interfaces = %+v", st.Interfaces)
	}
}

// A scan that adds a title to a shared library moves SystemUpdateID on, so
// clients drop their cached listings.
func TestUpdateIDFollowsTheLibraries(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	updateID := func() string {
		body := `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>` +
			`<u:GetSystemUpdateID xmlns:u="` + cdsType + `"></u:GetSystemUpdateID></s:Body></s:Envelope>`
		w := f.do("POST", "/dlna/control/cds", f.home, body, map[string]string{"SOAPACTION": `"` + cdsType + `#GetSystemUpdateID"`})
		b := w.Body.String()
		i, j := strings.Index(b, "<Id>"), strings.Index(b, "</Id>")
		if i < 0 || j < i {
			t.Fatalf("GetSystemUpdateID = %s", b)
		}
		return b[i+4 : j]
	}
	first := updateID()
	if again := updateID(); again != first {
		t.Fatalf("nothing changed, yet the id moved from %s to %s", first, again)
	}
	// A scan adds a movie to Movies (shared) and tells DLNA it finished.
	if _, err := f.db.Exec(`INSERT INTO items (id, library_id, kind, group_key, title, sort_title, added_at, updated_at)
		VALUES (11, ?, 'movie', 'new', 'New Film', 'New Film', 5, 5)`, libMovies); err != nil {
		t.Fatal(err)
	}
	f.s.Changed()
	second := updateID()
	if second == first {
		t.Fatalf("a new title in a shared library left SystemUpdateID at %s", first)
	}
	// Browse carries the same id.
	w := f.do("POST", "/dlna/control/cds", f.home, browseBody("0", "BrowseDirectChildren", 0, 0), browseAction)
	if !strings.Contains(w.Body.String(), "<UpdateID>"+second+"</UpdateID>") {
		t.Errorf("Browse's UpdateID is not %s: %s", second, w.Body.String())
	}
	// A change in a library DLNA does not share is none of its clients' business.
	if _, err := f.db.Exec(`UPDATE items SET updated_at = 99 WHERE id = ?`, privateItem); err != nil {
		t.Fatal(err)
	}
	f.s.Changed()
	if third := updateID(); third != second {
		t.Errorf("a change in an unshared library moved the id from %s to %s", second, third)
	}
	// Artwork: a new poster in a shared library moves it; so does a poster
	// row deleted without touching its item (the newest change stays the
	// same, only the count drops); an unshared library's posters do not.
	step := func(what, q string, args ...any) string {
		t.Helper()
		before := updateID()
		if _, err := f.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
		f.s.Changed()
		after := updateID()
		t.Logf("%s: %s -> %s", what, before, after)
		return map[bool]string{true: "moved", false: "same"}[after != before]
	}
	if got := step("new poster, shared", `UPDATE artwork SET updated_at = 50 WHERE item_id = ?`, movieItem); got != "moved" {
		t.Error("a changed poster in a shared library left SystemUpdateID alone")
	}
	if got := step("poster deleted, shared", `DELETE FROM artwork WHERE item_id = ?`, showItem); got != "moved" {
		t.Error("a poster deleted in a shared library left SystemUpdateID alone")
	}
	if got := step("new poster, unshared", `UPDATE artwork SET updated_at = 999 WHERE item_id = ?`, privateItem); got != "same" {
		t.Error("a poster in an unshared library moved SystemUpdateID")
	}
	if got := step("poster deleted, unshared", `DELETE FROM artwork WHERE item_id = ?`, privateItem); got != "same" {
		t.Error("a poster deleted in an unshared library moved SystemUpdateID")
	}
}

// A reply waiting out its MX delay is sent with the port in force when it
// goes, not the one when the search came in.
func TestDelayedReplyUsesTheCurrentPort(t *testing.T) {
	l := newLive(t, true)
	l.s.replyDelay = func(mx int) time.Duration {
		if mx > 0 {
			return 400 * time.Millisecond
		}
		return 0
	}
	a, b := freePort(t), freePort(t)
	if err := l.save(true, a); err != nil {
		t.Fatal(err)
	}
	ssdpAddr := l.s.run.ssdp.conn.LocalAddr().(*net.UDPAddr)
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	search := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: upnp:rootdevice\r\n\r\n"
	if _, err := c.WriteToUDP([]byte(search), ssdpAddr); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // the search is in, its reply waiting
	if err := l.save(true, b); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2048)
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	n, _, err := c.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("no reply: %v", err)
	}
	if loc := header(string(buf[:n]), "LOCATION"); loc != "http://127.0.0.1:"+strconv.Itoa(b)+descPath {
		t.Errorf("delayed reply sent LOCATION %s, want the new port %d", loc, b)
	}
}

func TestLimiter(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	l := newLimiter()
	l.SetClock(func() time.Time { return now })
	a, b := netip.MustParseAddr("192.168.1.50"), netip.MustParseAddr("192.168.1.51")
	for i := range perSourceBurst {
		if !l.Allow(a) {
			t.Fatalf("search %d from a refused inside its burst", i+1)
		}
	}
	if l.Allow(a) {
		t.Fatal("a got past its burst")
	}
	if !l.Allow(b) {
		t.Fatal("b refused because a used up its own tokens")
	}
	now = now.Add(time.Second)
	got := 0
	for range 5 {
		if l.Allow(a) {
			got++
		}
	}
	if got != 2 {
		t.Fatalf("a second later, a got %d more, want exactly two", got)
	}
	// The whole LAN: enough sources to drain the global bucket.
	m := newLimiter()
	m.SetClock(func() time.Time { return now })
	allowed := 0
	for i := range 64 {
		src := netip.AddrFrom4([4]byte{192, 168, 1, byte(i + 1)})
		for range perSourceBurst {
			if m.Allow(src) {
				allowed++
			}
		}
	}
	if allowed != globalBurst {
		t.Fatalf("all sources together got %d, want the global burst %d", allowed, globalBurst)
	}
	if m.Allow(netip.MustParseAddr("192.168.1.200")) {
		t.Fatal("a new source got past an empty global bucket")
	}
	now = now.Add(time.Second)
	if !m.Allow(netip.MustParseAddr("192.168.1.200")) {
		t.Fatal("the global bucket did not refill")
	}
}

// A flood of searches from one device gets a handful of replies, not one per
// search, even with no MX delay to slow it down.
func TestSSDPFloodIsLimited(t *testing.T) {
	l := newLive(t, true)
	if err := l.save(true, freePort(t)); err != nil {
		t.Fatal(err)
	}
	ssdpAddr := l.s.run.ssdp.conn.LocalAddr().(*net.UDPAddr)
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	search := []byte("M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nST: ssdp:all\r\n\r\n")
	for range 200 {
		if _, err := c.WriteToUDP(search, ssdpAddr); err != nil {
			t.Fatal(err)
		}
	}
	buf := make([]byte, 2048)
	replies := 0
	_ = c.SetReadDeadline(time.Now().Add(800 * time.Millisecond))
	for {
		if _, _, err := c.ReadFromUDP(buf); err != nil {
			break
		}
		replies++
	}
	// The burst, plus what refills in about a second, six replies each.
	if limit := (perSourceBurst + 3) * 6; replies == 0 || replies > limit {
		t.Fatalf("200 searches got %d replies, want 1 to %d", replies, limit)
	}
}

func TestReplyDelayIsCapped(t *testing.T) {
	t.Parallel()
	for _, mx := range []int{0, -1} {
		if d := randomDelay(mx); d != 0 {
			t.Errorf("randomDelay(%d) = %v, want 0", mx, d)
		}
	}
	for range 2000 {
		if d := randomDelay(120); d < 0 || d >= maxReplyDelayS*time.Second {
			t.Fatalf("randomDelay(120) = %v, want under %ds", d, maxReplyDelayS)
		}
	}
}

// A full subscription table drops the least recently renewed one rather
// than refusing everyone for half an hour.
func TestSubscriptionsEvictOldest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sub := func() string {
		w := f.do("SUBSCRIBE", "/dlna/event/cds", f.home, "", map[string]string{"NT": "upnp:event", "CALLBACK": "<http://192.168.1.50:5000/ev>"})
		if w.Code != http.StatusOK {
			t.Fatalf("subscribe: %d", w.Code)
		}
		return raw(w.Header(), "SID")
	}
	first := sub()
	time.Sleep(2 * time.Millisecond)
	var last string
	for range maxSubs {
		last = sub()
	}
	renew := func(sid string) int {
		return f.do("SUBSCRIBE", "/dlna/event/cds", f.home, "", map[string]string{"SID": sid}).Code
	}
	if c := renew(first); c != http.StatusPreconditionFailed {
		t.Errorf("the oldest subscription survived a full table: %d", c)
	}
	if c := renew(last); c != http.StatusOK {
		t.Errorf("the newest subscription: %d", c)
	}
	if n := len(f.s.subs.m); n > maxSubs {
		t.Errorf("%d subscriptions kept, cap %d", n, maxSubs)
	}
}

// UDP 1900 is shared with another media server that lets it be shared; one
// that holds it alone is named in the error Settings shows.
func TestSSDPPortSharingAndHeld(t *testing.T) {
	shared, err := listenUDP("127.0.0.1:0") // as Plex or minidlna would, with reuse
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = shared.Close() }()
	l := newLive(t, true)
	l.s.ssdpListen = shared.LocalAddr().String()
	if err := l.save(true, freePort(t)); err != nil {
		t.Fatalf("sharing UDP %s with a socket that allows it: %v", l.s.ssdpListen, err)
	}

	held, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}) // no reuse
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	m := newLive(t, true)
	m.s.ssdpListen = held.LocalAddr().String()
	err = m.save(true, freePort(t))
	var ue *UnavailableError
	if !errors.As(err, &ue) || !strings.Contains(ue.Msg, "held by another program") || !strings.Contains(ue.Msg, "DLNA is off") {
		t.Fatalf("a UDP port held alone: %v", err)
	}
	st, _ := m.s.Status(context.Background())
	if st.Running || !strings.Contains(st.Error, "held by another program") {
		t.Errorf("status: running %v, error %q", st.Running, st.Error)
	}
}

// Off, Settings still shows which network DLNA would use.
func TestStatusNamesTheInterfaces(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	st, err := f.s.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Running || len(st.Interfaces) != 1 || st.Interfaces[0].Name != "lo" || st.Interfaces[0].Subnet != "127.0.0.0/8" || st.ConfiguredPort != 0 {
		t.Fatalf("status = %+v", st)
	}
	f.s.pick = func() ([]Iface, error) { return nil, errNoIface }
	if st, _ := f.s.Status(context.Background()); len(st.Interfaces) != 0 || st.InterfacesError == "" {
		t.Fatalf("no interface: %+v", st)
	}
}

func TestBroadcastAddress(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"192.168.1.0/24": "192.168.1.255", "10.0.0.0/8": "10.255.255.255", "192.168.0.0/23": "192.168.1.255",
		"0.0.0.0/0": "255.255.255.255", "192.168.1.20/32": "192.168.1.20", "192.168.1.4/30": "192.168.1.7",
	} {
		if got := broadcast(netip.MustParsePrefix(in)); got.String() != want {
			t.Errorf("broadcast(%s) = %s, want %s", in, got, want)
		}
	}
}
