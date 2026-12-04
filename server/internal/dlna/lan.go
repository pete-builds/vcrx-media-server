package dlna

import (
	"github.com/pete-builds/vcrx-media-server/server/internal/lan"
)

// The home-network helpers DLNA shares with mDNS discovery live in package
// lan; these names keep DLNA's own code and tests reading as before.

// Iface is one IPv4 address on a home network interface DLNA is offered on.
type Iface = lan.Iface

type osIface = lan.OSIface

var errNoIface = lan.ErrNoIface

func systemIfaces() ([]osIface, error) { return lan.SystemIfaces() }

// pickIfaces chooses the interfaces DLNA is offered on (dlna.interfaces, or
// the home network found automatically).
func pickIfaces(all []osIface, names []string) ([]Iface, error) {
	return lan.Pick(all, names, "DLNA", "dlna.interfaces")
}

var (
	clientAllowed  = lan.ClientAllowed
	ifaceFor       = lan.IfaceFor
	broadcast      = lan.Broadcast
	sameIfaces     = lan.SameIfaces
	listenUDP      = lan.ListenUDP
	joinGroup      = lan.JoinGroup
	setMulticastIF = lan.SetMulticastIF
)

// SSDP search limits. A search for ssdp:all is answered with six packets, so
// one device gets at most a burst of 8 searches and then 2 a second, and the
// whole LAN 64 and then 32 a second. A TV searches a handful of times when it
// opens its media list, far inside both.
const (
	perSourceBurst = 8
	perSourceRate  = 2.0
	globalBurst    = 64
	globalRate     = 32.0
	maxSources     = 1024
)

type limiter = lan.Limiter

func newLimiter() *limiter {
	return lan.NewLimiter(lan.Rates{PerSourceBurst: perSourceBurst, PerSourceRate: perSourceRate,
		GlobalBurst: globalBurst, GlobalRate: globalRate, MaxSources: maxSources})
}
