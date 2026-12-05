// Package mdns lets the VCRX apps find the server on the home network: it
// advertises _vcrx._tcp over multicast DNS (RFC 6762, RFC 6763), so a new TV
// or phone lists the server and connects with one press.
//
// It is a responder for this server's own names only, never a general one.
// It answers PTR, SRV, TXT and A questions for _vcrx._tcp.local, this
// server's instance and its own host name, and nothing else; it never
// relays, caches or answers for another device.
//
// It runs only on the home interfaces (the same choice DLNA makes: private
// IPv4, never Docker, Tailscale or other virtual interfaces), and answers
// only devices inside those interfaces' subnets.
//
// Every packet leaves from UDP 5353: answers and announcements to
// 224.0.0.251:5353 out of the interface asked on, and a unicast answer (the
// QU bit, or a plain resolver asking from another port) straight back to the
// asker. Replies are rate limited per asker and in all.
//
// TXT says only the server's name, id, version, port and path "/": no user,
// library or account data. IPv4 only.
//
// It is on by default (mdns.enabled in vcrx.yaml, VCRX_MDNS), and an admin
// turns it off or on in Settings at once, without a restart.
package mdns

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/pete-builds/vcrx-media-server/server/internal/lan"
)

// Port is mDNS's UDP port, fixed by the standard.
const Port = 5353

// groupAddr is the mDNS IPv4 multicast group.
var groupAddr = netip.MustParseAddrPort("224.0.0.251:5353")

// Answer limits. Each query gets at most one packet back. A phone or TV
// browsing asks a few times in its first seconds and then less and less
// often, far inside these.
var rates = lan.Rates{PerSourceBurst: 16, PerSourceRate: 4, GlobalBurst: 128, GlobalRate: 64, MaxSources: 1024}

// Options configure a Service.
type Options struct {
	DB         *sql.DB
	Log        *slog.Logger
	ServerName string
	// ServerID is the server's stable identity (db.ServerID), carried in TXT.
	ServerID string
	Version  string
	// Port is the main server's port, where the apps connect.
	Port int
	// Bind is the main server's listen address (VCRX_BIND). A specific
	// address limits the advert to the interface that has it; loopback
	// refuses to advertise at all, since no other device could connect.
	Bind string
	// Default is mdns.enabled from vcrx.yaml: whether it runs until an
	// admin chooses in Settings.
	Default bool
	// Interfaces is the mdns.interfaces override; empty picks automatically.
	Interfaces []string
}

// UnavailableError means mDNS could not start as asked (UDP 5353 held, no
// home interface).
type UnavailableError struct{ Msg string }

func (e *UnavailableError) Error() string { return e.Msg }

// Service is the mDNS advertiser. It is safe for concurrent use.
type Service struct {
	opt   Options
	limit *lan.Limiter

	mu      sync.Mutex
	run     *responder
	lastErr string

	// Test seams, set only by this package's tests.
	pick          func() ([]lan.Iface, error)
	listenAddr    string
	joinGroup     bool
	group         netip.AddrPort
	allowLoopback bool
	announceGap   time.Duration
	onDied        func() // called, under mu, once died has dropped a responder
}

// New makes a Service that is off; Start turns it on unless it was turned
// off.
func New(o Options) *Service {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	s := &Service{opt: o, limit: lan.NewLimiter(rates), listenAddr: "0.0.0.0:" + strconv.Itoa(Port), joinGroup: true,
		group: groupAddr, announceGap: time.Second}
	s.pick = func() ([]lan.Iface, error) {
		all, err := lan.SystemIfaces()
		if err != nil {
			return nil, fmt.Errorf("could not list network interfaces: %w", err)
		}
		return lan.Pick(all, o.Interfaces, "Finding the server on the network", "mdns.interfaces")
	}
	return s
}

// settingKey is the settings row an admin's choice is kept in; absent, the
// vcrx.yaml default holds.
const settingKey = "mdns_enabled"

// load reads the admin's choice: enabled, and whether one was made at all.
func (s *Service) load(ctx context.Context) (enabled, chosen bool, err error) {
	var v string
	err = s.opt.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, settingKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return s.opt.Default, false, nil
	}
	if err != nil {
		return false, false, err
	}
	if b, perr := strconv.ParseBool(v); perr == nil {
		return b, true, nil
	}
	// A value that is not a boolean (edited by hand) counts as no choice.
	return s.opt.Default, false, nil
}

func (s *Service) store(ctx context.Context, enabled bool) error {
	_, err := s.opt.DB.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		settingKey, strconv.FormatBool(enabled), time.Now().UnixMilli())
	return err
}

// Start turns mDNS on unless it is off in Settings (or by default). A
// failure to start is logged and shown in Settings; it does not stop the
// server. It re-checks the interfaces every five minutes and stops (with a
// goodbye) when ctx ends.
func (s *Service) Start(ctx context.Context) error {
	on, _, err := s.load(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	err = s.applyLocked(on)
	s.mu.Unlock()
	if err != nil {
		s.opt.Log.Warn("Finding the server on the network (mDNS) could not start", "err", err)
	} else if on {
		s.opt.Log.Info("mDNS on: apps on the home network can find this server", "service", ServiceType)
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

// refresh restarts the advertiser when the home interfaces changed, or when
// it failed before and may work now.
func (s *Service) refresh(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	on, _, err := s.load(ctx)
	if err != nil || !on {
		return
	}
	before := s.lastErr
	if err := s.applyLocked(on); err != nil && err.Error() != before {
		s.opt.Log.Warn("mDNS could not start", "err", err)
	}
}

// Stop turns mDNS off without changing the saved choice.
func (s *Service) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
}

// Save turns mDNS on or off at once and keeps the choice. When it cannot be
// turned on (UDP 5353 held, no home interface) nothing is saved and the
// error is returned and shown in Settings.
func (s *Service) Save(ctx context.Context, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, _, err := s.load(ctx)
	if err != nil {
		return err
	}
	if err := s.applyLocked(enabled); err != nil {
		return err
	}
	if err := s.store(ctx, enabled); err != nil {
		if rerr := s.applyLocked(old); rerr != nil {
			s.opt.Log.Error("mDNS: could not go back to the saved choice", "err", rerr)
		}
		return err
	}
	s.opt.Log.Info("mDNS setting saved", "enabled", enabled)
	return nil
}

// ifaces is the home interfaces, narrowed to the main server's bind address
// when it names one.
func (s *Service) ifaces() ([]lan.Iface, error) {
	all, err := s.pick()
	if err != nil {
		return nil, err
	}
	bind, narrow := bindAddr(s.opt.Bind)
	if !narrow {
		return all, nil
	}
	if bind.IsLoopback() {
		return nil, fmt.Errorf("the server listens on %s only (VCRX_BIND), which no other device can reach; "+
			"for the apps to find it, it must listen on 0.0.0.0 or its home network address", bind)
	}
	var out []lan.Iface
	for _, f := range all {
		if f.Addr == bind {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the server listens on %s only (VCRX_BIND), which is not on a home network interface", bind)
	}
	return out, nil
}

// bindAddr is the main server's bind address when it names one IP address;
// empty, 0.0.0.0, :: or a host name do not narrow the advert.
func bindAddr(bind string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(bind)
	if err != nil || a.IsUnspecified() {
		return netip.Addr{}, false
	}
	return a.Unmap(), true
}

// applyLocked makes the running state match enabled. On failure mDNS is off
// and lastErr says why.
func (s *Service) applyLocked(enabled bool) (err error) {
	defer func() {
		if err != nil {
			s.lastErr = err.Error()
		} else {
			s.lastErr = ""
		}
	}()
	if !enabled {
		s.stopLocked()
		return nil
	}
	ifaces, err := s.ifaces()
	if err != nil {
		// No home interface left to advertise on: the old responder must not
		// go on advertising the addresses it had.
		s.stopLocked()
		return &UnavailableError{Msg: err.Error() + "."}
	}
	if s.run != nil && lan.SameIfaces(s.run.ifaces, ifaces) {
		return nil
	}
	// The same UDP port on new interfaces: the old socket says goodbye and
	// closes first.
	s.stopLocked()
	r, err := s.listen(ifaces)
	if err != nil {
		return &UnavailableError{Msg: socketError(err)}
	}
	s.run = r
	r.start()
	return nil
}

// died is called, on a goroutine of its own, when r's socket fails for good
// outside a shutdown. It takes s.mu, which close (holding s.mu) never waits
// on, since this goroutine is not one close waits for. If r is still the
// running responder it is closed and dropped, and lastErr says why, so
// Settings shows mDNS as not running and the next refresh starts it again.
func (s *Service) died(r *responder, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run != r {
		return
	}
	s.stopLocked()
	s.lastErr = fmt.Sprintf("Finding the server on the network stopped: the socket failed (%v). It will be tried again.", err)
	if s.onDied != nil {
		s.onDied()
	}
}

func (s *Service) stopLocked() {
	if s.run == nil {
		return
	}
	s.run.close()
	s.run = nil
}

// socketError says why UDP 5353 could not be used, plainly.
func socketError(err error) string {
	if errors.Is(err, syscall.EADDRINUSE) {
		return fmt.Sprintf("UDP %d is held by another program on this host that does not share it. "+
			"An mDNS responder such as avahi normally shares it; check what holds the port.", Port)
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		err = op.Err
	}
	return fmt.Sprintf("Finding the server on the network (UDP %d) could not start (%v).", Port, err)
}

// Interface is one home network address the server is advertised on.
type Interface struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Subnet  string `json:"subnet"`
}

// Status is what Settings shows.
type Status struct {
	Enabled bool `json:"enabled"`
	Running bool `json:"running"`
	// Default is mdns.enabled from vcrx.yaml; Chosen is whether an admin
	// has chosen in Settings, which then holds over the default.
	Default     bool   `json:"default"`
	Chosen      bool   `json:"chosen"`
	ServiceType string `json:"service_type"`
	Instance    string `json:"instance"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	MDNSPort    int    `json:"mdns_port"`
	// Interfaces are where it runs, or would run if turned on now.
	Interfaces      []Interface `json:"interfaces"`
	InterfacesError string      `json:"interfaces_error,omitempty"`
	Error           string      `json:"error,omitempty"`
}

// Status reports the choice and what is actually running.
func (s *Service) Status(ctx context.Context) (Status, error) {
	on, chosen, err := s.load(ctx)
	if err != nil {
		return Status{}, err
	}
	ad := newAdvert(s.opt.ServerName, s.opt.ServerID, s.opt.Version, s.opt.Port)
	out := Status{Enabled: on, Default: s.opt.Default, Chosen: chosen, ServiceType: ServiceType,
		Instance: ad.instance[0], Host: ad.host[0] + ".local", Port: s.opt.Port, MDNSPort: Port, Interfaces: []Interface{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	out.Error = s.lastErr
	var ifaces []lan.Iface
	if s.run != nil {
		out.Running = true
		ifaces = s.run.ifaces
	} else if ifaces, err = s.ifaces(); err != nil {
		out.InterfacesError = err.Error()
	}
	for _, f := range ifaces {
		out.Interfaces = append(out.Interfaces, Interface{Name: f.Name, Address: f.Addr.String(), Subnet: f.Prefix.String()})
	}
	return out, nil
}
