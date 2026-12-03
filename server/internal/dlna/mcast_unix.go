//go:build unix

package dlna

import (
	"net"
	"net/netip"
	"runtime"
	"syscall"
)

// reuseControl sets SO_REUSEADDR (and SO_REUSEPORT on the BSDs and macOS,
// where binding a shared UDP port needs it) before the SSDP socket binds.
func reuseControl(_, _ string, c syscall.RawConn) error {
	var serr error
	err := c.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
		if serr == nil && runtime.GOOS != "linux" {
			serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, reusePort, 1)
		}
	})
	if err != nil {
		return err
	}
	return serr
}

// joinGroup adds the SSDP group on the interface that owns ifAddr.
func joinGroup(c *net.UDPConn, group net.IP, ifAddr netip.Addr) error {
	mreq := &syscall.IPMreq{}
	copy(mreq.Multiaddr[:], group.To4())
	a := ifAddr.As4()
	copy(mreq.Interface[:], a[:])
	return sockopt(c, func(fd int) error {
		return syscall.SetsockoptIPMreq(fd, syscall.IPPROTO_IP, syscall.IP_ADD_MEMBERSHIP, mreq)
	})
}

// setMulticastIF makes the next NOTIFY leave by the interface that owns ifAddr.
func setMulticastIF(c *net.UDPConn, ifAddr netip.Addr) error {
	a := ifAddr.As4()
	return sockopt(c, func(fd int) error {
		return syscall.SetsockoptInet4Addr(fd, syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, a)
	})
}

func sockopt(c *net.UDPConn, f func(fd int) error) error {
	rc, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var serr error
	if err := rc.Control(func(fd uintptr) { serr = f(int(fd)) }); err != nil {
		return err
	}
	return serr
}
