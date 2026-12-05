// Package lan holds what the home-network features (DLNA, mDNS discovery)
// share: which interfaces are the home network, which addresses may be
// answered, UDP sockets that share a port with other programs on the host,
// multicast membership, and rate limiting of answers.
package lan

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"sort"
	"strings"
)

// Iface is one IPv4 address on a home network interface that a feature is
// offered on: listeners bind to Addr, multicast groups are joined there, and
// only clients inside Prefix are answered.
type Iface struct {
	Name   string
	Index  int
	Addr   netip.Addr
	Prefix netip.Prefix
}

// skipPrefixes are interface names that are never the home network: container
// and VM bridges, VPNs and overlays. On a typical host these are Docker's
// docker0 and br-*, Incus's incusbr0, and tailscale0.
var skipPrefixes = []string{
	"docker", "br-", "veth", "tailscale", "incus", "lxc", "lxd", "virbr", "vnet", "vmnet", "vboxnet",
	"cni", "flannel", "cali", "weave", "kube", "podman", "cilium", "zt", "wg", "tun", "tap", "utun",
	"ipsec", "ppp", "awdl", "llw", "anpi", "bridge", "gif", "stf", "ap",
}

// cgnat is 100.64.0.0/10, which Tailscale uses for its addresses. It is never
// a home LAN here, whatever an interface says.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// VirtualName reports whether an interface name is a container bridge, VPN or
// other virtual interface.
func VirtualName(name string) bool {
	n := strings.ToLower(name)
	for _, p := range skipPrefixes {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

// HomeAddr reports whether an address may be offered on the home network: a
// private IPv4 address (10/8, 172.16/12, 192.168/16), never loopback or
// Tailscale's range.
func HomeAddr(a netip.Addr) bool {
	a = a.Unmap()
	return a.Is4() && a.IsPrivate() && !a.IsLoopback() && !cgnat.Contains(a)
}

// OSIface is what Pick needs from one interface, so the choice can be tested
// without the machine's real interfaces.
type OSIface struct {
	Name  string
	Index int
	Flags net.Flags
	Addrs []netip.Prefix
}

// SystemIfaces lists this machine's interfaces and their addresses.
func SystemIfaces() ([]OSIface, error) {
	list, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	out := make([]OSIface, 0, len(list))
	for _, ifi := range list {
		addrs, err := ifi.Addrs()
		if err != nil {
			continue
		}
		o := OSIface{Name: ifi.Name, Index: ifi.Index, Flags: ifi.Flags}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipn.IP)
			if !ok {
				continue
			}
			ones, _ := ipn.Mask.Size()
			o.Addrs = append(o.Addrs, netip.PrefixFrom(ip.Unmap(), ones))
		}
		out = append(out, o)
	}
	return out, nil
}

// ErrNoIface is returned, wrapped, when no interface qualifies.
var ErrNoIface = errors.New("no home network interface found")

// Pick chooses the interfaces a feature is offered on. what names the feature
// in errors ("DLNA") and key its vcrx.yaml override ("dlna.interfaces"). With
// names set (that override) only those are used, and each must exist;
// without, every interface that is up, takes multicast, is not loopback or
// point to point, and is not a known virtual one. Either way only private IPv4
// addresses are used, never loopback or Tailscale's range.
func Pick(all []OSIface, names []string, what, key string) ([]Iface, error) {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	found := map[string]bool{}
	var out []Iface
	for _, o := range all {
		if len(want) > 0 {
			if !want[o.Name] {
				continue
			}
			found[o.Name] = true
		} else if VirtualName(o.Name) || o.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		if o.Flags&net.FlagUp == 0 || o.Flags&net.FlagMulticast == 0 || o.Flags&net.FlagLoopback != 0 {
			continue
		}
		for _, p := range o.Addrs {
			if !HomeAddr(p.Addr()) {
				continue
			}
			out = append(out, Iface{Name: o.Name, Index: o.Index, Addr: p.Addr().Unmap(), Prefix: p.Masked()})
		}
	}
	for _, n := range names {
		if !found[n] {
			return nil, fmt.Errorf("%s names %q, which this machine does not have", key, n)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: %s needs an interface that is up, takes multicast and has a private IPv4 address (set %s in vcrx.yaml to name one)",
			ErrNoIface, what, key)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Addr.Less(out[j].Addr)
	})
	return out, nil
}

// SameIfaces reports whether two picks are the same.
func SameIfaces(a, b []Iface) bool { return slices.Equal(a, b) }

// ClientAllowed reports whether a client address may be answered: inside the
// subnet of one of the chosen interfaces, and never loopback or Tailscale.
// Loopback matters on a host where a reverse proxy forwards from 127.0.0.1;
// allowLoopback is a test seam that only tests set.
func ClientAllowed(ifaces []Iface, a netip.Addr, allowLoopback bool) bool {
	a = a.Unmap()
	if !a.Is4() || cgnat.Contains(a) || a.IsUnspecified() || a.IsMulticast() {
		return false
	}
	if a.IsLoopback() && !allowLoopback {
		return false
	}
	for _, f := range ifaces {
		if f.Prefix.Contains(a) {
			// Never the subnet's own or broadcast address: a search
			// "from" the broadcast address would be answered to every
			// device on the LAN. A /31 or /32 has neither (RFC 3021):
			// both of its addresses are hosts.
			if f.Prefix.Bits() > 30 {
				return true
			}
			return a != f.Prefix.Masked().Addr() && a != Broadcast(f.Prefix)
		}
	}
	return false
}

// Broadcast is an IPv4 prefix's last address.
func Broadcast(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	// Set every host bit, a byte at a time.
	for i := range b {
		if keep := p.Bits() - 8*i; keep < 8 {
			b[i] |= 0xff >> max(keep, 0)
		}
	}
	return netip.AddrFrom4(b)
}

// IfaceFor is the interface whose subnet holds a client, for the addresses
// written into the replies it gets.
func IfaceFor(ifaces []Iface, a netip.Addr) (Iface, bool) {
	a = a.Unmap()
	for _, f := range ifaces {
		if f.Prefix.Contains(a) {
			return f, true
		}
	}
	return Iface{}, false
}
