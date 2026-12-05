//go:build unix

package lan

import (
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

// ReuseControl sets SO_REUSEADDR and SO_REUSEPORT before a UDP socket binds,
// so VCRX can share a well-known port (SSDP's 1900, mDNS's 5353) with another
// program on the host, whichever of the two that one set.
func ReuseControl(_, _ string, c syscall.RawConn) error {
	var serr error
	err := c.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
		if serr == nil {
			serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, ReusePort, 1)
		}
	})
	if err != nil {
		return err
	}
	return serr
}

// JoinGroup adds a multicast group on the interface that owns ifAddr.
func JoinGroup(c *net.UDPConn, group net.IP, ifAddr netip.Addr) error {
	mreq := &syscall.IPMreq{}
	copy(mreq.Multiaddr[:], group.To4())
	a := ifAddr.As4()
	copy(mreq.Interface[:], a[:])
	return sockopt(c, func(fd int) error {
		return syscall.SetsockoptIPMreq(fd, syscall.IPPROTO_IP, syscall.IP_ADD_MEMBERSHIP, mreq)
	})
}

// SetMulticastIF makes the next multicast packet leave by the interface that
// owns ifAddr.
func SetMulticastIF(c *net.UDPConn, ifAddr netip.Addr) error {
	a := ifAddr.As4()
	return sockopt(c, func(fd int) error {
		return syscall.SetsockoptInet4Addr(fd, syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, a)
	})
}

// SetTTL sets the IP TTL of every packet the socket sends, multicast and
// unicast. mDNS sends with 255 (RFC 6762 section 11), so a receiver can tell
// a packet came from its own link. The multicast TTL is a single byte, which
// Linux, macOS and the BSDs all take.
func SetTTL(c *net.UDPConn, ttl uint8) error {
	return sockopt(c, func(fd int) error {
		if err := unix.SetsockoptByte(fd, unix.IPPROTO_IP, unix.IP_MULTICAST_TTL, ttl); err != nil {
			return err
		}
		return unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_TTL, int(ttl))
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
