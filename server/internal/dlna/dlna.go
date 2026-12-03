// Package dlna is a UPnP AV / DLNA media server for the home network: smart
// TVs, consoles, VLC and Kodi find VCRX over SSDP and browse and play the
// libraries an admin ticked, with no VCRX app and no sign-in.
//
// Because there is no sign-in, everything here is fenced to the home LAN:
//
//   - It is off until an admin turns it on in Settings, and shares only the
//     libraries ticked there. Every request checks both again.
//   - It has its own listener (3751 by default, never the main port, which a
//     reverse proxy may forward from loopback), bound only to the chosen home
//     interfaces' addresses, and it answers only clients inside those
//     interfaces' subnets. Loopback and Tailscale are refused.
//   - SSDP answers and announces only on those interfaces, and every packet
//     it sends leaves from its UDP 1900 socket: M-SEARCH replies to the LAN
//     device that asked, NOTIFY to 239.255.255.250:1900. Nothing opens an
//     outbound TCP connection, so UPnP event callbacks are never made.
//   - A file is reached only by its database id, never by a path or name from
//     the request, and only if its library is shared.
package dlna

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// SSDPPort is fixed by the UPnP standard; only the HTTP port can move.
const SSDPPort = 1900

// ssdpGroup is the SSDP multicast group.
var ssdpGroup = &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: SSDPPort}

// Artwork renders cached JPEGs for what Browse lists. Each method returns a
// file path built by the artwork services, never from the request.
type Artwork interface {
	ItemPoster(ctx context.Context, itemID int64) (string, error)
	AlbumCover(ctx context.Context, albumID int64) (string, error)
	BookCover(ctx context.Context, bookID int64) (string, error)
}

// Options configure a Service.
type Options struct {
	DB  *sql.DB
	Log *slog.Logger
	// Art may be nil: then nothing has artwork.
	Art        Artwork
	ServerName string
	Version    string
	// DefaultPort is used when the saved settings name no port; MainPort is
	// the main server's port, which DLNA never takes.
	DefaultPort int
	MainPort    int
	// Interfaces is the dlna.interfaces override; empty picks automatically.
	Interfaces []string
}

// BadRequestError is a setting that is refused as given.
type BadRequestError struct{ Msg string }

func (e *BadRequestError) Error() string { return e.Msg }

// UnavailableError means DLNA could not start as asked (a port taken, no home
// interface); what was running before keeps running.
type UnavailableError struct{ Msg string }

func (e *UnavailableError) Error() string { return e.Msg }

// Service is the DLNA server. It is safe for concurrent use.
type Service struct {
	opt  Options
	uuid string

	mu      sync.Mutex
	run     *running
	lastErr string

	on       atomic.Bool
	ifaces   atomic.Pointer[[]Iface]
	updateID atomic.Uint32
	subs     subscriptions
	handler  http.Handler

	// Test seams, set only by this package's tests.
	pick          func() ([]Iface, error) // the home interfaces
	allowLoopback bool
	ssdpListen    string       // where the SSDP socket binds
	joinGroup     bool         // join the multicast group on each interface
	notifyTo      *net.UDPAddr // where NOTIFY goes
	replyDelay    func(mx int) time.Duration
}

type running struct {
	port   int
	ifaces []Iface
	hs     *http.Server
	ssdp   *ssdpServer
}

// New makes a Service that is off; Start turns on whatever was saved.
func New(o Options) *Service {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.DefaultPort == 0 {
		o.DefaultPort = 3751
	}
	s := &Service{opt: o, ssdpListen: "0.0.0.0:" + strconv.Itoa(SSDPPort), joinGroup: true,
		notifyTo: ssdpGroup, replyDelay: randomDelay}
	s.subs.m = map[string]time.Time{}
	s.pick = func() ([]Iface, error) {
		all, err := systemIfaces()
		if err != nil {
			return nil, &UnavailableError{Msg: "Could not list network interfaces: " + err.Error()}
		}
		return pickIfaces(all, o.Interfaces)
	}
	s.updateID.Store(1)
	s.handler = s.routes()
	return s
}

// Start loads the saved settings and turns DLNA on if they say so. A failure
// to start (a port taken) is logged and shown in Settings; it does not stop
// the server. It re-checks the interfaces every five minutes, so a changed
// LAN address is picked up, and turns DLNA off (with ssdp:byebye) when ctx
// ends.
func (s *Service) Start(ctx context.Context) error {
	st, id, err := load(ctx, s.opt.DB)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.uuid = id
	err = s.applyLocked(st)
	s.mu.Unlock()
	if err != nil {
		s.opt.Log.Error("DLNA is on in Settings but could not start", "err", err)
	} else if st.Enabled {
		s.opt.Log.Info("DLNA on", "port", s.effectivePort(st.Port), "libraries", len(st.LibraryIDs))
	}
	go func() {
		t := time.NewTicker(5 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				s.Stop()
				return
			case <-t.C:
				s.refresh(ctx)
			}
		}
	}()
	return nil
}

// refresh re-applies the saved settings, which restarts DLNA only when the
// home interfaces changed (or it failed before and may work now).
func (s *Service) refresh(ctx context.Context) {
	st, _, err := load(ctx, s.opt.DB)
	if err != nil || !st.Enabled {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.lastErr
	if err := s.applyLocked(st); err != nil && err.Error() != before {
		s.opt.Log.Warn("DLNA could not start", "err", err)
	}
}

// Stop turns DLNA off without changing the saved settings.
func (s *Service) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
}

func (s *Service) effectivePort(p int) int {
	if p == 0 {
		return s.opt.DefaultPort
	}
	return p
}

// validate checks settings as given, before anything is bound.
func (s *Service) validate(ctx context.Context, st Settings) error {
	if st.Port != 0 && (st.Port < 1024 || st.Port > 65535) {
		return &BadRequestError{Msg: fmt.Sprintf("The DLNA port must be between 1024 and 65535, not %d.", st.Port)}
	}
	if p := s.effectivePort(st.Port); p == s.opt.MainPort {
		return &BadRequestError{Msg: fmt.Sprintf("Port %d is the main server's port; DLNA needs a port of its own.", p)}
	}
	if len(st.LibraryIDs) > 1000 {
		return &BadRequestError{Msg: "Too many libraries."}
	}
	for _, id := range st.LibraryIDs {
		var n int
		if err := s.opt.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM libraries WHERE id = ?`, id).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return &BadRequestError{Msg: fmt.Sprintf("There is no library %d.", id)}
		}
	}
	return nil
}

// Save checks new settings, applies them at once (no restart), and stores
// them. When they cannot be applied (the port is taken), nothing is stored,
// what ran before keeps running, and the error is returned and shown in
// Settings.
func (s *Service) Save(ctx context.Context, st Settings) error {
	if err := s.validate(ctx, st); err != nil {
		return err
	}
	old, _, err := load(ctx, s.opt.DB)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.uuid == "" {
		_, s.uuid, err = load(ctx, s.opt.DB)
		if err != nil {
			return err
		}
	}
	if err := s.applyLocked(st); err != nil {
		return err
	}
	if err := save(ctx, s.opt.DB, st); err != nil {
		if rerr := s.applyLocked(old); rerr != nil {
			s.opt.Log.Error("DLNA: could not go back to the saved settings", "err", rerr)
		}
		return err
	}
	// Clients cache listings by SystemUpdateID; a changed set of libraries
	// must look like a change.
	s.updateID.Add(1)
	s.opt.Log.Info("DLNA settings saved", "enabled", st.Enabled, "port", s.effectivePort(st.Port), "libraries", len(st.LibraryIDs))
	return nil
}

// applyLocked makes the running state match st. On failure the previous
// state keeps running where it can, and lastErr says why.
func (s *Service) applyLocked(st Settings) (err error) {
	defer func() {
		if err != nil {
			s.lastErr = err.Error()
		} else {
			s.lastErr = ""
		}
	}()
	if !st.Enabled {
		s.stopLocked()
		return nil
	}
	port := s.effectivePort(st.Port)
	if port == s.opt.MainPort {
		return &UnavailableError{Msg: fmt.Sprintf("Port %d is the main server's port; choose another DLNA port.", port)}
	}
	ifaces, err := s.pick()
	if err != nil {
		return &UnavailableError{Msg: err.Error()}
	}
	old := s.run
	if old != nil && old.port == port && sameIfaces(old.ifaces, ifaces) {
		return nil
	}
	if old != nil && (old.port == port || !sameIfaces(old.ifaces, ifaces)) {
		// The same port on new addresses, or new addresses altogether: the
		// old sockets go first. If the new ones fail, DLNA is off.
		s.stopLocked()
		old = nil
	}
	hs, err := s.listenHTTP(ifaces, port)
	if err != nil {
		if old != nil {
			return &UnavailableError{Msg: fmt.Sprintf("Port %d could not be used (%v). DLNA stays on port %d.", port, unwrapSys(err), old.port)}
		}
		return &UnavailableError{Msg: fmt.Sprintf("Port %d could not be used (%v). DLNA is off.", port, unwrapSys(err))}
	}
	if old != nil {
		// A new port on the same interfaces: say goodbye at the old address,
		// stop serving it, and announce the new one from the same SSDP socket.
		old.ssdp.byebye()
		_ = old.hs.Close()
		old.ssdp.retarget(port)
		s.run = &running{port: port, ifaces: ifaces, hs: hs, ssdp: old.ssdp}
		old.ssdp.alive()
		return nil
	}
	s.ifaces.Store(&ifaces)
	d, err := s.listenSSDP(ifaces, port)
	if err != nil {
		_ = hs.Close()
		return &UnavailableError{Msg: fmt.Sprintf("SSDP (UDP %d) could not start (%v). DLNA is off.", SSDPPort, unwrapSys(err))}
	}
	s.run = &running{port: port, ifaces: ifaces, hs: hs, ssdp: d}
	s.on.Store(true)
	d.start()
	return nil
}

// stopLocked says ssdp:byebye and closes every DLNA socket.
func (s *Service) stopLocked() {
	s.on.Store(false)
	if s.run == nil {
		return
	}
	s.run.ssdp.byebye()
	s.run.ssdp.close()
	_ = s.run.hs.Close()
	s.run = nil
	empty := []Iface{}
	s.ifaces.Store(&empty)
}

// listenHTTP binds port on each chosen interface address and starts serving.
// Either every address binds or none stays open.
func (s *Service) listenHTTP(ifaces []Iface, port int) (*http.Server, error) {
	var lns []net.Listener
	seen := map[netip.Addr]bool{}
	for _, f := range ifaces {
		if seen[f.Addr] {
			continue
		}
		seen[f.Addr] = true
		ln, err := net.Listen("tcp4", netip.AddrPortFrom(f.Addr, uint16(port)).String()) //nolint:gosec // port is checked to be 1024 to 65535
		if err != nil {
			for _, l := range lns {
				_ = l.Close()
			}
			return nil, err
		}
		lns = append(lns, ln)
	}
	hs := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		// Requests are small (a SOAP call, a GET); a stream is all response,
		// so this bounds a slow request body without cutting a stream off.
		ReadTimeout:    30 * time.Second,
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 16 << 10,
		ErrorLog:       slog.NewLogLogger(s.opt.Log.Handler(), slog.LevelDebug),
	}
	for _, ln := range lns {
		go func() { _ = hs.Serve(ln) }()
	}
	return hs, nil
}

// unwrapSys trims "listen tcp4 1.2.3.4:5: bind: " down to the reason.
func unwrapSys(err error) error {
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		return op.Err
	}
	return err
}

// Address is one place DLNA is offered.
type Address struct {
	Interface string `json:"interface"`
	URL       string `json:"url"`
}

// Status is what Settings shows.
type Status struct {
	Enabled      bool      `json:"enabled"`
	Running      bool      `json:"running"`
	Port         int       `json:"port"`
	DefaultPort  int       `json:"default_port"`
	MainPort     int       `json:"main_port"`
	SSDPPort     int       `json:"ssdp_port"`
	FriendlyName string    `json:"friendly_name"`
	Addresses    []Address `json:"addresses"`
	Libraries    []Library `json:"libraries"`
	Error        string    `json:"error,omitempty"`
}

// Status reports the saved settings and what is actually running.
func (s *Service) Status(ctx context.Context) (Status, error) {
	st, _, err := load(ctx, s.opt.DB)
	if err != nil {
		return Status{}, err
	}
	libs, err := libraries(ctx, s.opt.DB)
	if err != nil {
		return Status{}, err
	}
	out := Status{Enabled: st.Enabled, Port: s.effectivePort(st.Port), DefaultPort: s.opt.DefaultPort, MainPort: s.opt.MainPort,
		SSDPPort: SSDPPort, FriendlyName: s.opt.ServerName, Libraries: libs, Addresses: []Address{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	out.Error = s.lastErr
	if s.run != nil {
		out.Running = true
		out.Port = s.run.port
		for _, f := range s.run.ifaces {
			out.Addresses = append(out.Addresses, Address{Interface: f.Name,
				URL: "http://" + netip.AddrPortFrom(f.Addr, uint16(s.run.port)).String() + descPath}) //nolint:gosec // checked port
		}
	}
	return out, nil
}
