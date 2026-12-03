package dlna

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// live is a fixture whose Service binds real loopback sockets: TCP for HTTP,
// UDP for SSDP, and a UDP socket standing in for the multicast group so the
// NOTIFY messages can be read.
type live struct {
	*fixture
	notify *net.UDPConn
}

func newLive(t *testing.T, allowLoopback bool) *live {
	t.Helper()
	f := newFixture(t)
	f.s.allowLoopback = allowLoopback
	f.s.on.Store(false)
	n, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Close() })
	f.s.notifyTo = n.LocalAddr().(*net.UDPAddr)
	t.Cleanup(f.s.Stop)
	return &live{fixture: f, notify: n}
}

func (l *live) save(enabled bool, port int, libs ...int64) error {
	if libs == nil {
		libs = []int64{libMovies}
	}
	return l.s.Save(context.Background(), Settings{Enabled: enabled, Port: port, LibraryIDs: libs})
}

// notices reads NOTIFY messages until want of them have arrived.
func (l *live) notices(t *testing.T, want int) []string {
	t.Helper()
	var out []string
	buf := make([]byte, 2048)
	_ = l.notify.SetReadDeadline(time.Now().Add(8 * time.Second))
	for len(out) < want {
		n, _, err := l.notify.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("waiting for NOTIFY %d of %d: %v (got %q)", len(out)+1, want, err, out)
		}
		out = append(out, string(buf[:n]))
	}
	return out
}

func header(msg, name string) string {
	for _, line := range strings.Split(msg, "\r\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(k, name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func answers(t *testing.T, port int) bool {
	t.Helper()
	resp, err := get(t, "http://127.0.0.1:"+strconv.Itoa(port)+descPath)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode == http.StatusOK && strings.Contains(string(b), "MediaServer:1")
}

func closed(t *testing.T, port int) bool {
	t.Helper()
	c, err := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(port), time.Second)
	if err != nil {
		return true
	}
	_ = c.Close()
	return false
}

func savedPort(t *testing.T, l *live) (bool, int) {
	t.Helper()
	st, _, err := load(context.Background(), l.db)
	if err != nil {
		t.Fatal(err)
	}
	return st.Enabled, st.Port
}

// On, a port change, and off, each applied at once: the new port answers,
// the old one closes, and TVs hear byebye from the old address and alive
// from the new one.
func TestPortChangeAtRuntime(t *testing.T) {
	l := newLive(t, true)
	a, b := freePort(t), freePort(t)
	if !closed(t, a) {
		t.Fatal("DLNA off, yet the port is open")
	}
	if err := l.save(true, a); err != nil {
		t.Fatal(err)
	}
	if !answers(t, a) {
		t.Fatalf("port %d does not answer after turning DLNA on", a)
	}
	alive := l.notices(t, 6)
	for _, m := range alive {
		if header(m, "NTS") != "ssdp:alive" || header(m, "LOCATION") != "http://127.0.0.1:"+strconv.Itoa(a)+descPath {
			t.Fatalf("first announcement: %q", m)
		}
	}
	// The second announcement, three seconds in.
	_ = l.notices(t, 6)

	if err := l.save(true, b); err != nil {
		t.Fatal(err)
	}
	if !answers(t, b) {
		t.Errorf("new port %d does not answer", b)
	}
	if !closed(t, a) {
		t.Errorf("old port %d still open after the change", a)
	}
	msgs := l.notices(t, 12)
	for i, m := range msgs {
		switch {
		case i < 6 && header(m, "NTS") != "ssdp:byebye":
			t.Errorf("message %d after the change is %q, want byebye first", i, header(m, "NTS"))
		case i >= 6 && (header(m, "NTS") != "ssdp:alive" || header(m, "LOCATION") != "http://127.0.0.1:"+strconv.Itoa(b)+descPath):
			t.Errorf("message %d after the change: %q", i, m)
		}
	}
	if on, p := savedPort(t, l); !on || p != b {
		t.Errorf("saved %v %d, want on %d", on, p, b)
	}

	if err := l.save(false, b); err != nil {
		t.Fatal(err)
	}
	if !closed(t, b) {
		t.Error("DLNA off, yet its port is still open")
	}
	for _, m := range l.notices(t, 6) {
		if header(m, "NTS") != "ssdp:byebye" {
			t.Errorf("turning off sent %q", header(m, "NTS"))
		}
	}
	st, err := l.s.Status(context.Background())
	if err != nil || st.Running || st.Enabled || len(st.Addresses) != 0 {
		t.Errorf("status after off: %+v %v", st, err)
	}
}

// A port in use is reported, nothing is saved, and DLNA stays where it was.
func TestBindFailureIsReported(t *testing.T) {
	l := newLive(t, true)
	taken, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	tp := taken.Addr().(*net.TCPAddr).Port

	// From off: refused, still off, nothing saved.
	err = l.save(true, tp)
	var ue *UnavailableError
	if !errors.As(err, &ue) || !strings.Contains(ue.Msg, strconv.Itoa(tp)) || !strings.Contains(ue.Msg, "DLNA is off") {
		t.Fatalf("enabling on a taken port: %v", err)
	}
	if on, _ := savedPort(t, l); on {
		t.Error("a failed start was saved as on")
	}
	st, _ := l.s.Status(context.Background())
	if st.Running || st.Error == "" {
		t.Errorf("status after a failed start: %+v", st)
	}

	// From on: refused, still on the old port, which still answers.
	a := freePort(t)
	if err := l.save(true, a); err != nil {
		t.Fatal(err)
	}
	if st, _ := l.s.Status(context.Background()); st.Error != "" {
		t.Errorf("a good save left the old error: %q", st.Error)
	}
	err = l.save(true, tp)
	if !errors.As(err, &ue) || !strings.Contains(ue.Msg, "stays on port "+strconv.Itoa(a)) {
		t.Fatalf("moving to a taken port: %v", err)
	}
	if !answers(t, a) {
		t.Error("the old port stopped answering after a failed move")
	}
	if on, p := savedPort(t, l); !on || p != a {
		t.Errorf("saved %v %d after a failed move, want on %d", on, p, a)
	}
	st, _ = l.s.Status(context.Background())
	if !st.Running || st.Port != a || !strings.Contains(st.Error, strconv.Itoa(tp)) {
		t.Errorf("status after a failed move: %+v", st)
	}
}

func TestBadSettingsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for name, st := range map[string]Settings{
		"too low":       {Enabled: true, Port: 80},
		"just too low":  {Enabled: true, Port: 1023},
		"too high":      {Enabled: true, Port: 65536},
		"negative":      {Enabled: true, Port: -1},
		"main port":     {Enabled: true, Port: 3750},
		"main port off": {Enabled: false, Port: 3750},
		"no library":    {Enabled: true, Port: 4000, LibraryIDs: []int64{999}},
	} {
		var bad *BadRequestError
		if err := f.s.Save(context.Background(), st); !errors.As(err, &bad) {
			t.Errorf("%s: %v, want a BadRequestError", name, err)
		}
	}
	if on, _ := savedPort(t, &live{fixture: f}); on {
		t.Error("a refused setting was saved")
	}
	// The default port is refused too when it is the main port.
	g := newFixture(t)
	g.s.opt.MainPort = g.s.opt.DefaultPort
	var bad *BadRequestError
	if err := g.s.Save(context.Background(), Settings{Enabled: true}); !errors.As(err, &bad) {
		t.Errorf("default port equal to the main port: %v", err)
	}
}

// An M-SEARCH from the LAN is answered from the SSDP socket itself (source
// port 1900 in production), with this server's LOCATION; one from outside
// (here loopback, with loopback not allowed) gets nothing.
func TestSSDPReply(t *testing.T) {
	l := newLive(t, true)
	port := freePort(t)
	if err := l.save(true, port); err != nil {
		t.Fatal(err)
	}
	ssdpAddr := l.s.run.ssdp.conn.LocalAddr().(*net.UDPAddr)
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	search := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: urn:schemas-upnp-org:device:MediaServer:1\r\n\r\n"
	if _, err := c.WriteToUDP([]byte(search), ssdpAddr); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2048)
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	n, from, err := c.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("no reply: %v", err)
	}
	reply := string(buf[:n])
	if from.Port != ssdpAddr.Port {
		t.Errorf("reply came from port %d, not the SSDP socket's %d", from.Port, ssdpAddr.Port)
	}
	if !strings.HasPrefix(reply, "HTTP/1.1 200 OK\r\n") || header(reply, "ST") != deviceType ||
		header(reply, "USN") != "uuid:"+l.s.uuid+"::"+deviceType || header(reply, "LOCATION") != "http://127.0.0.1:"+strconv.Itoa(port)+descPath {
		t.Errorf("reply = %q", reply)
	}
	// ssdp:all gets one reply per target.
	if _, err := c.WriteToUDP([]byte(strings.Replace(search, "ST: urn:schemas-upnp-org:device:MediaServer:1", "ST: ssdp:all", 1)), ssdpAddr); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for range 6 {
		n, _, err := c.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("ssdp:all: %v after %v", err, got)
		}
		got[header(string(buf[:n]), "ST")] = true
	}
	if len(got) != 6 {
		t.Errorf("ssdp:all answered %v", got)
	}
	// Something else's search gets nothing.
	if _, err := c.WriteToUDP([]byte(strings.Replace(search, "MediaServer:1", "MediaRenderer:1", 1)), ssdpAddr); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	if n, _, err := c.ReadFromUDP(buf); err == nil {
		t.Errorf("a MediaRenderer search was answered: %q", buf[:n])
	}
}

func TestSSDPIgnoresOutsiders(t *testing.T) {
	l := newLive(t, false) // loopback is outside, as in production
	// pick hands out loopback; with loopback refused this is a server on an
	// interface whose own subnet is not allowed, so start it by hand.
	l.s.mu.Lock()
	d, err := l.s.listenSSDP(mustPick(t, l.s), freePort(t))
	l.s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	go d.serve()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	search := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: ssdp:all\r\n\r\n"
	if _, err := c.WriteToUDP([]byte(search), d.conn.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2048)
	_ = c.SetReadDeadline(time.Now().Add(700 * time.Millisecond))
	if n, _, err := c.ReadFromUDP(buf); err == nil {
		t.Errorf("a loopback search was answered: %q", buf[:n])
	}
}

func mustPick(t *testing.T, s *Service) []Iface {
	t.Helper()
	f, err := s.pick()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// The device UUID is made once and kept, or every TV would list the server
// again as a new one after each restart.
func TestDeviceUUIDIsStable(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, a, err := load(context.Background(), f.db)
	if err != nil {
		t.Fatal(err)
	}
	_, b, err := load(context.Background(), f.db)
	if err != nil || a != b || len(a) != 36 || a != f.s.uuid {
		t.Fatalf("uuid %q then %q (%v)", a, b, err)
	}
}
