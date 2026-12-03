package dlna

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// UPnP types this server is found by.
const (
	deviceType     = "urn:schemas-upnp-org:device:MediaServer:1"
	cdsType        = "urn:schemas-upnp-org:service:ContentDirectory:1"
	cmsType        = "urn:schemas-upnp-org:service:ConnectionManager:1"
	mrrType        = "urn:microsoft.com:service:X_MS_MediaReceiverRegistrar:1"
	descPath       = "/dlna/device.xml"
	maxAge         = 1800
	announceEvery  = 10 * time.Minute
	maxPending     = 32
	maxSSDPPacket  = 2048
	maxReplyDelayS = 5
)

// target is one thing a search can ask for: its NT or ST, and the USN that
// answers for it.
type target struct{ nt, usn string }

func targets(uuid string) []target {
	u := "uuid:" + uuid
	return []target{
		{"upnp:rootdevice", u + "::upnp:rootdevice"},
		{u, u},
		{deviceType, u + "::" + deviceType},
		{cdsType, u + "::" + cdsType},
		{cmsType, u + "::" + cmsType},
		{mrrType, u + "::" + mrrType},
	}
}

// matchST is what an M-SEARCH for st is answered with: every target for
// ssdp:all, the one it names, or nothing.
func matchST(uuid, st string) []target {
	all := targets(uuid)
	if st == "ssdp:all" {
		return all
	}
	for _, t := range all {
		if t.nt == st || (strings.HasPrefix(st, "uuid:") && strings.EqualFold(t.nt, st)) {
			return []target{t}
		}
	}
	return nil
}

// parseMSearch reads an SSDP M-SEARCH. It returns ok false for anything else
// (NOTIFY from other devices, responses, junk).
func parseMSearch(b []byte) (st string, mx int, ok bool) {
	if !bytes.HasPrefix(b, []byte("M-SEARCH ")) {
		return "", 0, false
	}
	req, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(b)))
	if err != nil || req.Method != "M-SEARCH" || req.RequestURI != "*" {
		return "", 0, false
	}
	if strings.Trim(req.Header.Get("MAN"), `"`) != "ssdp:discover" {
		return "", 0, false
	}
	st = strings.TrimSpace(req.Header.Get("ST"))
	if st == "" {
		return "", 0, false
	}
	mx = -1
	if v := req.Header.Get("MX"); v != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n < 0 {
			return "", 0, false
		}
		mx = n
	}
	return st, mx, true
}

// randomDelay spreads replies over MX seconds (at most five), as the standard
// asks, so a room of devices does not answer at once. No MX (a unicast
// search) is answered at once.
func randomDelay(mx int) time.Duration {
	if mx <= 0 {
		return 0
	}
	mx = min(mx, maxReplyDelayS)
	return time.Duration(rand.Int64N(int64(mx) * int64(time.Second))) //nolint:gosec // jitter, not a secret
}

// ssdpServer answers M-SEARCH and sends NOTIFY, all from one UDP socket bound
// to port 1900. The outbound firewall on a host like nix1 allows exactly that:
// UDP from source port 1900 to the LAN, and to 239.255.255.250:1900.
type ssdpServer struct {
	svc      *Service
	conn     *net.UDPConn
	notifyTo *net.UDPAddr
	setIF    func(netip.Addr) error
	pending  chan struct{}
	done     chan struct{}
	once     sync.Once

	mu     sync.Mutex
	ifaces []Iface
	port   int
}

func (s *Service) listenSSDP(ifaces []Iface, port int) (*ssdpServer, error) {
	conn, err := listenUDP(s.ssdpListen)
	if err != nil {
		return nil, err
	}
	d := &ssdpServer{svc: s, conn: conn, notifyTo: s.notifyTo, ifaces: ifaces, port: port,
		pending: make(chan struct{}, maxPending), done: make(chan struct{}), setIF: func(netip.Addr) error { return nil }}
	if s.joinGroup {
		joined := map[string]bool{}
		for _, f := range ifaces {
			// One membership per interface, however many addresses it has:
			// a second join of the same group there fails.
			if joined[f.Name] {
				continue
			}
			joined[f.Name] = true
			if err := joinGroup(conn, ssdpGroup.IP, f.Addr); err != nil {
				_ = conn.Close()
				return nil, fmt.Errorf("join the SSDP group on %s: %w", f.Name, err)
			}
		}
		d.setIF = func(a netip.Addr) error { return setMulticastIF(conn, a) }
	}
	return d, nil
}

func (d *ssdpServer) start() {
	go d.serve()
	go func() {
		// UDP drops packets: announce again shortly after starting, then
		// well inside max-age.
		d.alive()
		t := time.NewTimer(3 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-d.done:
				return
			case <-t.C:
				d.alive()
				t.Reset(announceEvery)
			}
		}
	}()
}

func (d *ssdpServer) close() {
	d.once.Do(func() {
		close(d.done)
		_ = d.conn.Close()
	})
}

func (d *ssdpServer) retarget(port int) {
	d.mu.Lock()
	d.port = port
	d.mu.Unlock()
}

func (d *ssdpServer) state() ([]Iface, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ifaces, d.port
}

func (d *ssdpServer) serve() {
	buf := make([]byte, maxSSDPPacket)
	for {
		n, src, err := d.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			select {
			case <-d.done:
				return
			default:
			}
			d.svc.opt.Log.Warn("DLNA: SSDP read", "err", err)
			return
		}
		if n == len(buf) {
			continue // too long to be a real search; dropped, never half read
		}
		ifaces, _ := d.state()
		if _, ok := ifaceFor(ifaces, src.Addr()); !ok || !clientAllowed(ifaces, src.Addr(), d.svc.allowLoopback) {
			continue
		}
		st, mx, ok := parseMSearch(buf[:n])
		if !ok {
			continue
		}
		ts := matchST(d.svc.uuid, st)
		if len(ts) == 0 || !d.svc.limit.allow(src.Addr().Unmap()) {
			continue
		}
		select {
		case d.pending <- struct{}{}:
		default:
			continue // a flood of searches: drop rather than queue
		}
		delay := d.svc.replyDelay(mx)
		go func() {
			defer func() { <-d.pending }()
			if delay > 0 {
				t := time.NewTimer(delay)
				defer t.Stop()
				select {
				case <-d.done:
					return
				case <-t.C:
				}
			}
			// The address and port are read when the reply goes, not when the
			// search came: a port change in between must not send a TV to a
			// port that has closed.
			ifaces, port := d.state()
			f, ok := ifaceFor(ifaces, src.Addr())
			if !ok {
				return
			}
			for _, t := range ts {
				_, _ = d.conn.WriteToUDPAddrPort(d.svc.searchReply(t, f.Addr, port), src)
			}
		}()
	}
}

func location(a netip.Addr, port int) string {
	return "http://" + netip.AddrPortFrom(a, uint16(port)).String() + descPath //nolint:gosec // checked port
}

func (s *Service) serverHeader() string {
	return runtime.GOOS + "/1.0 UPnP/1.0 VCRX/" + s.opt.Version
}

func (s *Service) searchReply(t target, a netip.Addr, port int) []byte {
	return []byte("HTTP/1.1 200 OK\r\n" +
		"CACHE-CONTROL: max-age=" + strconv.Itoa(maxAge) + "\r\n" +
		"DATE: " + time.Now().UTC().Format(http.TimeFormat) + "\r\n" +
		"EXT:\r\n" +
		"LOCATION: " + location(a, port) + "\r\n" +
		"SERVER: " + s.serverHeader() + "\r\n" +
		"ST: " + t.nt + "\r\n" +
		"USN: " + t.usn + "\r\n" +
		"Content-Length: 0\r\n\r\n")
}

func (s *Service) notify(t target, nts string, a netip.Addr, port int) []byte {
	b := "NOTIFY * HTTP/1.1\r\n" +
		"HOST: 239.255.255.250:1900\r\n" +
		"NT: " + t.nt + "\r\n" +
		"NTS: " + nts + "\r\n" +
		"USN: " + t.usn + "\r\n"
	if nts == "ssdp:alive" {
		b += "CACHE-CONTROL: max-age=" + strconv.Itoa(maxAge) + "\r\n" +
			"LOCATION: " + location(a, port) + "\r\n" +
			"SERVER: " + s.serverHeader() + "\r\n"
	}
	return []byte(b + "Content-Length: 0\r\n\r\n")
}

func (d *ssdpServer) alive()  { d.announce("ssdp:alive") }
func (d *ssdpServer) byebye() { d.announce("ssdp:byebye") }

// announce sends one NOTIFY per target out of each interface. The socket's
// multicast interface is switched for each, under the lock.
func (d *ssdpServer) announce(nts string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	select {
	case <-d.done:
		return
	default:
	}
	for _, f := range d.ifaces {
		if err := d.setIF(f.Addr); err != nil {
			d.svc.opt.Log.Warn("DLNA: SSDP interface", "interface", f.Name, "err", err)
			continue
		}
		for _, t := range targets(d.svc.uuid) {
			if _, err := d.conn.WriteToUDP(d.svc.notify(t, nts, f.Addr, d.port), d.notifyTo); err != nil {
				d.svc.opt.Log.Debug("DLNA: SSDP notify", "interface", f.Name, "err", err)
			}
		}
	}
}

// listenUDP binds the SSDP socket with address reuse, so VCRX can share UDP
// 1900 with another media server on the same host.
func listenUDP(addr string) (*net.UDPConn, error) {
	lc := net.ListenConfig{Control: reuseControl}
	pc, err := lc.ListenPacket(context.Background(), "udp4", addr)
	if err != nil {
		return nil, err
	}
	return pc.(*net.UDPConn), nil
}
