//go:build !unix

package dlna

import (
	"errors"
	"net"
	"net/netip"
	"syscall"
)

var errNoMulticast = errors.New("DLNA's SSDP needs a Unix host")

func reuseControl(_, _ string, _ syscall.RawConn) error { return errNoMulticast }

func joinGroup(*net.UDPConn, net.IP, netip.Addr) error { return errNoMulticast }

func setMulticastIF(*net.UDPConn, netip.Addr) error { return errNoMulticast }
