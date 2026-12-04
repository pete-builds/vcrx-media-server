//go:build unix

package lan

import (
	"syscall"
	"testing"
)

// A discovery socket really carries SO_REUSEADDR and SO_REUSEPORT, on every
// platform it builds for (linux/amd64 once had no SO_REUSEPORT in syscall).
func TestDiscoverySocketSharesThePort(t *testing.T) {
	t.Parallel()
	c, err := ListenUDP("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if ReusePort == 0 {
		t.Fatal("ReusePort is 0 on this platform")
	}
	rc, err := c.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var addr, port int
	var aerr, perr error
	if err := rc.Control(func(fd uintptr) {
		addr, aerr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR)
		port, perr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, ReusePort)
	}); err != nil {
		t.Fatal(err)
	}
	if aerr != nil || perr != nil || addr == 0 || port == 0 {
		t.Fatalf("SO_REUSEADDR %d (%v), SO_REUSEPORT %d (%v); want both on", addr, aerr, port, perr)
	}
}

// SetTTL leaves the socket sending with that TTL, multicast and unicast,
// on every platform it builds for (the multicast option is one byte).
func TestSetTTL(t *testing.T) {
	t.Parallel()
	c, err := ListenUDP("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	read := func() (mc, uc int) {
		t.Helper()
		if err := sockopt(c, func(fd int) error {
			var err error
			if mc, err = syscall.GetsockoptInt(fd, syscall.IPPROTO_IP, syscall.IP_MULTICAST_TTL); err != nil {
				return err
			}
			uc, err = syscall.GetsockoptInt(fd, syscall.IPPROTO_IP, syscall.IP_TTL)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return mc & 0xff, uc
	}
	// The control: a new socket does not start at 255.
	if mc, uc := read(); mc == 255 || uc == 255 {
		t.Fatalf("a fresh socket already has multicast TTL %d, TTL %d", mc, uc)
	}
	if err := SetTTL(c, 255); err != nil {
		t.Fatal(err)
	}
	if mc, uc := read(); mc != 255 || uc != 255 {
		t.Fatalf("multicast TTL %d, TTL %d; want 255 and 255", mc, uc)
	}
}
