package mdns

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/pete-builds/vcrx-media-server/server/internal/lan"
)

// amplifier is a query built to swell: a 252 byte junk name, one question
// this server answers, and 62 more questions whose names are two byte
// pointers to the junk name. A legacy reply echoing every question in full
// would send back about 16 KB for 663 bytes.
func amplifier() []byte {
	b := header(64)
	junk := name{strings.Repeat("a", 62), strings.Repeat("b", 62), strings.Repeat("c", 62), strings.Repeat("d", 62)}
	b = appendName(b, junk)
	b = binary.BigEndian.AppendUint16(b, typeA)
	b = binary.BigEndian.AppendUint16(b, classIN)
	b = appendName(b, serviceName)
	b = binary.BigEndian.AppendUint16(b, typePTR)
	b = binary.BigEndian.AppendUint16(b, classIN)
	for range 62 {
		b = append(b, 0xc0, headerLen, 0, typeA, 0, classIN)
	}
	return b
}

// A legacy reply is never a lever. A legacy query of more than one question
// gets no reply at all (the reply would have to repeat every one, written
// out in full); a single question is answered and repeated exactly. The same
// questions asked by multicast are still answered, with no question echoed.
func TestLegacyReplyNotAnAmplifier(t *testing.T) {
	t.Parallel()
	r := testResponder(t)
	now := time.Unix(1000, 0)
	query := amplifier()
	if _, err := parseQuery(query); err != nil {
		t.Fatalf("the amplifier query does not parse: %v", err)
	}
	if rp, ok := r.decide(query, ap("192.0.2.50:40000"), now); ok {
		t.Fatalf("a %d byte legacy query of 64 questions got a %d byte reply", len(query), len(rp.b))
	}
	two := buildQuery(8, q(serviceName, typePTR), q(r.ad.host, typeA))
	if rp, ok := r.decide(two, ap("192.0.2.50:40000"), now); ok {
		t.Fatalf("a legacy query of two questions answered: %d bytes", len(rp.b))
	}
	// The same 64 questions by multicast: answered, nothing echoed.
	rp, ok := r.decide(query, ap("192.0.2.52:5353"), now)
	if !ok {
		t.Fatal("multicast: the answerable question got no reply")
	}
	if _, qs, answers, _ := parseResponse(t, rp.b); len(qs) != 0 || answers[0].rtype != typePTR || len(rp.b) > len(query) {
		t.Fatalf("multicast: %d questions echoed, answers %v, %d bytes", len(qs), answers, len(rp.b))
	}
	// One question, legacy: answered, with exactly that question repeated.
	for _, one := range []question{q(r.ad.host, typeA), q(serviceName, typePTR), q(r.ad.instance, typeANY)} {
		b := buildQuery(7, one)
		rp, ok := r.decide(b, ap("192.0.2.51:40000"), now)
		if !ok {
			t.Fatalf("legacy %v: no reply", one.name)
		}
		id, qs, _, _ := parseResponse(t, rp.b)
		if id != 7 || len(qs) != 1 || !qs[0].name.equal(one.name) || qs[0].qtype != one.qtype || qs[0].class != one.class {
			t.Fatalf("legacy %v: id %d echoed %+v", one.name, id, qs)
		}
	}
}

// asks and answer agree on every question: answer finds something exactly
// when asks says the question is this server's.
func TestAsksAgreesWithAnswer(t *testing.T) {
	t.Parallel()
	ad := newAdvert("Den", testID, "1.2.3", 3750)
	addrs := []netip.Addr{eth0.Addr}
	names := []name{serviceName, ad.instance, ad.host, {"_http", "_tcp", "local"}, {"other", "local"}}
	for _, n := range names {
		for _, ty := range []uint16{typeA, typePTR, typeTXT, typeSRV, typeANY, 28} {
			for _, cl := range []uint16{classIN, classANY, 3} {
				qq := question{name: n, qtype: ty, class: cl}
				_, _, _, ok := ad.answer(query{questions: []question{qq}}, addrs)
				if got := ad.asks(qq); got != ok {
					t.Errorf("%v type %d class %d: asks %v, answer %v", n, ty, cl, got, ok)
				}
			}
		}
	}
}

// startLive turns a live Service on and reads its two announcements.
func startLive(t *testing.T, ctx context.Context) (*Service, *net.UDPConn) {
	t.Helper()
	s, group := live(t, true)
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if rs := read(t, group, 2*time.Second); len(rs) != 4 {
			t.Fatalf("announcement %d: %v", i+1, rs)
		}
	}
	return s, group
}

// After the goodbye nothing more goes out: no announcement and no reply that
// would put the server back in caches with full TTLs.
func TestNothingAfterGoodbye(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, group := startLive(t, ctx)
	s.mu.Lock()
	r := s.run
	s.mu.Unlock()
	addr := s.addr()

	r.announce(true)
	if rs := read(t, group, time.Second); len(rs) != 4 || rs[0].ttl != 0 {
		t.Fatalf("goodbye: %v", rs)
	}
	r.announce(false)
	if rs := read(t, group, 300*time.Millisecond); rs != nil {
		t.Fatalf("an announcement after the goodbye: %v", rs)
	}
	if rs := ask(t, addr); rs != nil {
		t.Fatalf("a reply after the goodbye: %v", rs)
	}
}

// A socket that fails outside a shutdown leaves mDNS not running, says why,
// and the next refresh starts it again.
func TestSocketFailureRestarts(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, group := startLive(t, ctx)
	died := make(chan struct{})
	s.mu.Lock()
	s.onDied = func() { close(died) }
	r := s.run
	s.mu.Unlock()

	_ = r.conn.Close() // the read fails, but nobody asked it to stop
	select {
	case <-died:
	case <-time.After(2 * time.Second):
		st, _ := s.Status(ctx)
		t.Fatalf("a dead socket still counts as running: %+v", st)
	}
	if st, _ := s.Status(ctx); st.Running || !strings.Contains(st.Error, "socket failed") {
		t.Fatalf("status after the socket failed: %+v", st)
	}
	s.refresh(ctx)
	if st, _ := s.Status(ctx); !st.Running || st.Error != "" {
		t.Fatalf("status after a refresh: %+v", st)
	}
	if rs := read(t, group, 2*time.Second); len(rs) != 4 || rs[0].ttl != otherTTL {
		t.Fatalf("announcement after the restart: %v", rs)
	}
	if rs := ask(t, s.addr()); len(rs) != 1 {
		t.Fatalf("query after the restart: %v", rs)
	}
}

// When the last home interface goes away the old responder says goodbye
// and stops, rather than going on advertising addresses it no longer has.
func TestNoInterfaceLeftStops(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, group := startLive(t, ctx)
	addr := s.addr()
	s.mu.Lock()
	s.pick = func() ([]lan.Iface, error) { return nil, errors.New("no home network interface") }
	s.mu.Unlock()
	s.refresh(ctx)
	if rs := read(t, group, time.Second); len(rs) != 4 || rs[0].ttl != 0 {
		t.Fatalf("goodbye: %v", rs)
	}
	if st, _ := s.Status(ctx); st.Running || !strings.Contains(st.Error, "no home network interface") {
		t.Fatalf("status: %+v", st)
	}
	if rs := ask(t, addr); rs != nil {
		t.Fatalf("answered with no interface: %v", rs)
	}
}

// When the choice cannot be saved, the running state goes back to what it
// was: turning on is undone.
func TestSaveRollsBack(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, group := live(t, false)
	for _, trig := range []string{
		`CREATE TRIGGER no_ins BEFORE INSERT ON settings WHEN NEW.key = 'mdns_enabled' BEGIN SELECT RAISE(ABORT, 'disk full'); END`,
		`CREATE TRIGGER no_upd BEFORE UPDATE ON settings WHEN NEW.key = 'mdns_enabled' BEGIN SELECT RAISE(ABORT, 'disk full'); END`,
	} {
		if _, err := s.opt.DB.ExecContext(ctx, trig); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Save(ctx, true); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("save: %v", err)
	}
	if st, _ := s.Status(ctx); st.Running || st.Chosen {
		t.Fatalf("status after a failed save: %+v", st)
	}
	// It said goodbye when it went back, and that was the last word. (The
	// first announcement may or may not have gone out before it: it runs on
	// its own goroutine, and nothing is sent once the goodbye has been.)
	var last []rr
	for {
		rs := read(t, group, 300*time.Millisecond)
		if rs == nil {
			break
		}
		last = rs
	}
	if len(last) != 4 || last[0].ttl != 0 {
		t.Fatalf("last packet was not the goodbye: %v", last)
	}
}

// A packet that fills the whole read buffer may have been cut short: it is
// dropped, never answered. One byte less is answered.
func TestFullBufferDropped(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, _ := startLive(t, ctx)
	addr := s.addr()
	send := func(size int) []rr {
		c := listener(t)
		b := buildQuery(9, q(newAdvert("Den", testID, "1.2.3", 3750).host, typeA))
		b = append(b, make([]byte, size-len(b))...)
		if _, err := c.WriteToUDPAddrPort(b, addr); err != nil {
			t.Fatalf("send %d bytes: %v", size, err)
		}
		return read(t, c, 500*time.Millisecond)
	}
	if rs := send(maxPacket); rs != nil {
		t.Fatalf("a %d byte packet answered: %v", maxPacket, rs)
	}
	if rs := send(maxPacket - 1); len(rs) != 1 {
		t.Fatalf("control: a %d byte packet not answered: %v", maxPacket-1, rs)
	}
}
