//go:build unix

package dlna

import (
	"syscall"
	"testing"
)

// The SSDP socket really carries SO_REUSEADDR and SO_REUSEPORT, on every
// platform it builds for (linux/amd64 once had no SO_REUSEPORT in syscall).
func TestSSDPSocketSharesThePort(t *testing.T) {
	t.Parallel()
	c, err := listenUDP("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if reusePort == 0 {
		t.Fatal("reusePort is 0 on this platform")
	}
	rc, err := c.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var addr, port int
	var aerr, perr error
	if err := rc.Control(func(fd uintptr) {
		addr, aerr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR)
		port, perr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, reusePort)
	}); err != nil {
		t.Fatal(err)
	}
	if aerr != nil || perr != nil || addr == 0 || port == 0 {
		t.Fatalf("SO_REUSEADDR %d (%v), SO_REUSEPORT %d (%v); want both on", addr, aerr, port, perr)
	}
}
