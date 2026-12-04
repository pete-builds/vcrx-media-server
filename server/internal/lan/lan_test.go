package lan

import (
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// Pick's errors name the feature and its own vcrx.yaml key, so DLNA and mDNS
// each say what to set.
func TestPickNamesTheFeature(t *testing.T) {
	t.Parallel()
	up := net.FlagUp | net.FlagMulticast
	all := []OSIface{
		{Name: "eth0", Index: 2, Flags: up, Addrs: []netip.Prefix{netip.MustParsePrefix("192.168.1.20/24"), netip.MustParsePrefix("fe80::1/64")}},
		{Name: "docker0", Index: 3, Flags: up, Addrs: []netip.Prefix{netip.PrefixFrom(netip.MustParseAddr("172.16.0.1"), 16)}},
		{Name: "tailscale0", Index: 4, Flags: up | net.FlagPointToPoint, Addrs: []netip.Prefix{netip.PrefixFrom(netip.MustParseAddr("100.101.102.103"), 32)}},
	}
	got, err := Pick(all, nil, "Finding the server", "mdns.interfaces")
	if err != nil || len(got) != 1 || got[0].Name != "eth0" || got[0].Addr != netip.MustParseAddr("192.168.1.20") {
		t.Fatalf("pick: %v %v", got, err)
	}
	if _, err := Pick(all, []string{"wlan9"}, "Finding the server", "mdns.interfaces"); err == nil || !strings.Contains(err.Error(), `mdns.interfaces names "wlan9"`) {
		t.Fatalf("missing name: %v", err)
	}
	_, err = Pick(all[1:], nil, "Finding the server", "mdns.interfaces")
	if !errors.Is(err, ErrNoIface) || !strings.Contains(err.Error(), "Finding the server needs") || !strings.Contains(err.Error(), "set mdns.interfaces") {
		t.Fatalf("no interface: %v", err)
	}
}

// Each limiter keeps its own rates.
func TestLimiterRates(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	l := NewLimiter(Rates{PerSourceBurst: 3, PerSourceRate: 1, GlobalBurst: 5, GlobalRate: 1, MaxSources: 2})
	l.SetClock(func() time.Time { return now })
	a, b, c := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2"), netip.MustParseAddr("192.0.2.3")
	got := 0
	for range 10 {
		if l.Allow(a) {
			got++
		}
	}
	if got != 3 {
		t.Fatalf("a got %d, want its burst of 3", got)
	}
	got = 0
	for range 3 {
		if l.Allow(b) {
			got++
		}
	}
	if got != 2 {
		t.Fatalf("b got %d, want the two global tokens left", got)
	}
	if l.Allow(c) {
		t.Fatal("a third source past MaxSources 2 while both are still draining")
	}
	now = now.Add(5 * time.Second)
	if !l.Allow(c) {
		t.Fatal("refilled sources are forgotten to make room")
	}
}
