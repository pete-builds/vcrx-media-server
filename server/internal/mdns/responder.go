package mdns

import (
	"encoding/binary"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/pete-builds/vcrx-media-server/server/internal/lan"
)

const (
	// maxPacket is the largest mDNS packet read (RFC 6762 section 17); a
	// packet that fills the buffer is dropped, never half read.
	maxPacket = 9000
	// mcastGap is how soon the same records may be multicast again on one
	// interface (RFC 6762 section 6): a second asker within it has already
	// heard the first answer.
	mcastGap = time.Second
)

// responder answers mDNS queries for this server's own names, from one UDP
// socket bound to port 5353, and announces them when it starts and says
// goodbye when it stops. Every packet it sends leaves from port 5353: to
// 224.0.0.251:5353 out of the interface the question came in on, or straight
// back to an asker on that interface's subnet.
type responder struct {
	svc    *Service
	conn   *net.UDPConn
	ad     advert
	ifaces []lan.Iface
	group  netip.AddrPort
	setIF  func(netip.Addr) error
	done   chan struct{}
	once   sync.Once
	wg     sync.WaitGroup

	mu        sync.Mutex // the socket's multicast interface, lastMcast and closing
	lastMcast map[string]time.Time
	// closing is set, under mu, as the goodbye goes out: after it nothing
	// else is sent, so no announcement or reply can follow the goodbye with
	// full TTLs and put the server back in caches.
	closing bool
}

func (s *Service) listen(ifaces []lan.Iface) (*responder, error) {
	conn, err := lan.ListenUDP(s.listenAddr)
	if err != nil {
		return nil, err
	}
	r := &responder{svc: s, conn: conn, ad: newAdvert(s.opt.ServerName, s.opt.ServerID, s.opt.Version, s.opt.Port),
		ifaces: ifaces, group: s.group, setIF: func(netip.Addr) error { return nil },
		done: make(chan struct{}), lastMcast: map[string]time.Time{}}
	if s.joinGroup {
		joined := map[string]bool{}
		for _, f := range ifaces {
			// One membership per interface, however many addresses it has.
			if joined[f.Name] {
				continue
			}
			joined[f.Name] = true
			if err := lan.JoinGroup(conn, net.IP(groupAddr.Addr().AsSlice()), f.Addr); err != nil {
				_ = conn.Close()
				return nil, &groupError{iface: f.Name, err: err}
			}
		}
		if err := lan.SetTTL(conn, 255); err != nil {
			_ = conn.Close()
			return nil, err
		}
		r.setIF = func(a netip.Addr) error { return lan.SetMulticastIF(conn, a) }
	}
	return r, nil
}

type groupError struct {
	iface string
	err   error
}

func (e *groupError) Error() string {
	return "join the mDNS group on " + e.iface + ": " + e.err.Error()
}
func (e *groupError) Unwrap() error { return e.err }

func (r *responder) start() {
	r.wg.Add(2)
	go func() {
		defer r.wg.Done()
		r.serve()
	}()
	go func() {
		defer r.wg.Done()
		// Announce twice, a second apart (RFC 6762 section 8.3), so a
		// device that is listening sees the server at once.
		r.announce(false)
		t := time.NewTimer(r.svc.announceGap)
		defer t.Stop()
		select {
		case <-r.done:
		case <-t.C:
			r.announce(false)
		}
	}()
}

// close says goodbye (the records with TTL 0, so caches drop the server at
// once) and closes the socket.
func (r *responder) close() {
	r.once.Do(func() {
		r.announce(true)
		close(r.done)
		_ = r.conn.Close()
		r.wg.Wait()
	})
}

// byIface groups the chosen addresses by interface name, in order.
func byIface(ifaces []lan.Iface) (names []string, addrs map[string][]netip.Addr, first map[string]netip.Addr) {
	addrs, first = map[string][]netip.Addr{}, map[string]netip.Addr{}
	for _, f := range ifaces {
		if _, ok := addrs[f.Name]; !ok {
			names = append(names, f.Name)
			first[f.Name] = f.Addr
		}
		addrs[f.Name] = append(addrs[f.Name], f.Addr)
	}
	return names, addrs, first
}

// announce multicasts every record on each interface, with that interface's
// addresses; goodbye sends them with TTL 0.
func (r *responder) announce(goodbye bool) {
	names, addrs, first := byIface(r.ifaces)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return
	}
	if goodbye {
		r.closing = true
	}
	for _, n := range names {
		if err := r.setIF(first[n]); err != nil {
			r.svc.opt.Log.Warn("mDNS: interface", "interface", n, "err", err)
			continue
		}
		b := message{answers: r.ad.all(addrs[n], goodbye)}.encode(false)
		if _, err := r.conn.WriteToUDPAddrPort(b, r.group); err != nil {
			r.svc.opt.Log.Debug("mDNS: announce", "interface", n, "err", err)
		}
	}
}

func (r *responder) serve() {
	buf := make([]byte, maxPacket)
	for {
		n, src, err := r.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			select {
			case <-r.done:
				return
			default:
			}
			// The socket failed for good: hand that to the Service, which
			// marks mDNS as not running so the next refresh starts it again.
			r.svc.opt.Log.Warn("mDNS: read", "err", err)
			go r.svc.died(r, err)
			return
		}
		if n == len(buf) {
			continue
		}
		r.handle(buf[:n], src)
	}
}

// reply is one packet to send: to a multicast group out of the interface
// that owns via, or straight to an asker (via invalid).
type reply struct {
	b   []byte
	to  netip.AddrPort
	via netip.Addr
}

// handle answers one packet, if it is a query for this server's names from
// a device on a home interface's subnet, within the rate limits.
func (r *responder) handle(b []byte, src netip.AddrPort) {
	rp, ok := r.decide(b, src, time.Now())
	if !ok {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return
	}
	if rp.via.IsValid() {
		if err := r.setIF(rp.via); err != nil {
			r.svc.opt.Log.Debug("mDNS: interface", "err", err)
			return
		}
	}
	if _, err := r.conn.WriteToUDPAddrPort(rp.b, rp.to); err != nil {
		r.svc.opt.Log.Debug("mDNS: reply", "to", rp.to, "err", err)
	}
}

// decide is what handle sends, without the socket, so tests can ask it
// directly. The checks run cheapest first, and the rate limit is spent only
// on a query this server answers.
func (r *responder) decide(b []byte, src netip.AddrPort, now time.Time) (reply, bool) {
	a := src.Addr().Unmap()
	src = netip.AddrPortFrom(a, src.Port())
	if src.Port() == 0 || !lan.ClientAllowed(r.ifaces, a, r.svc.allowLoopback) {
		return reply{}, false
	}
	f, ok := lan.IfaceFor(r.ifaces, a)
	if !ok {
		return reply{}, false
	}
	q, err := parseQuery(b)
	if err != nil {
		return reply{}, false
	}
	_, addrs, _ := byIface(r.ifaces)
	answers, extra, qu, ok := r.ad.answer(q, addrs[f.Name])
	if !ok {
		return reply{}, false
	}
	legacy := src.Port() != Port
	if legacy && len(q.questions) != 1 {
		// A legacy reply repeats the query's questions (RFC 6762 section
		// 6.7). Repeating many, each a two byte pointer in the query but
		// written out in full in the reply, would make a query of compressed
		// names come back many times larger, to a source address that may be
		// forged. Plain resolvers ask one question at a time: anything else
		// gets no reply.
		return reply{}, false
	}
	if !legacy && !qu {
		// A multicast reply: not more than once a second per interface for
		// the same records, whoever asked.
		key := f.Name + "|" + recordKey(answers)
		r.mu.Lock()
		last, seen := r.lastMcast[key]
		if seen && now.Sub(last) < mcastGap {
			r.mu.Unlock()
			return reply{}, false
		}
		if !r.svc.limit.Allow(a) {
			r.mu.Unlock()
			return reply{}, false
		}
		r.lastMcast[key] = now
		if len(r.lastMcast) > 64 {
			for k, t := range r.lastMcast {
				if now.Sub(t) >= mcastGap {
					delete(r.lastMcast, k)
				}
			}
		}
		r.mu.Unlock()
		return reply{b: message{answers: answers, extra: extra}.encode(false), to: r.group, via: f.Addr}, true
	}
	if !r.svc.limit.Allow(a) {
		return reply{}, false
	}
	if legacy {
		// A plain DNS resolver asking port 5353 directly (RFC 6762 section
		// 6.7): its id and its one question back, short TTLs, no
		// cache-flush bits.
		return reply{b: message{id: q.id, questions: q.questions, answers: answers, extra: extra}.encode(true), to: src}, true
	}
	return reply{b: message{answers: answers, extra: extra}.encode(false), to: src}, true
}

// recordKey names a set of answers by type, for the once-a-second rule.
func recordKey(rs []record) string {
	k := make([]byte, 0, 2*len(rs))
	for _, r := range rs {
		k = binary.BigEndian.AppendUint16(k, r.rtype)
	}
	return string(k)
}
