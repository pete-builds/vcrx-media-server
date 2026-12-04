//go:build !unix

package lan

import (
	"errors"
	"net"
	"net/netip"
	"syscall"
)

var errNoMulticast = errors.New("home network discovery (SSDP, mDNS) needs a Unix host")

// ReuseControl refuses: sharing a port needs a Unix host.
func ReuseControl(_, _ string, _ syscall.RawConn) error { return errNoMulticast }

// JoinGroup refuses: multicast needs a Unix host.
func JoinGroup(*net.UDPConn, net.IP, netip.Addr) error { return errNoMulticast }

// SetMulticastIF refuses: multicast needs a Unix host.
func SetMulticastIF(*net.UDPConn, netip.Addr) error { return errNoMulticast }

// SetTTL refuses: multicast needs a Unix host.
func SetTTL(*net.UDPConn, uint8) error { return errNoMulticast }
