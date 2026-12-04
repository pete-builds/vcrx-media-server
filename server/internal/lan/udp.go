package lan

import (
	"context"
	"net"
)

// ListenUDP binds a UDP socket with address reuse, so VCRX can share a
// well-known discovery port with another program on the same host.
func ListenUDP(addr string) (*net.UDPConn, error) {
	lc := net.ListenConfig{Control: ReuseControl}
	pc, err := lc.ListenPacket(context.Background(), "udp4", addr)
	if err != nil {
		return nil, err
	}
	return pc.(*net.UDPConn), nil
}
