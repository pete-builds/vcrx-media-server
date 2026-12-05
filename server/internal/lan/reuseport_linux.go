package lan

import "golang.org/x/sys/unix"

// ReusePort lets VCRX share a discovery port with another program on the host
// (Plex's DLNA, minidlna, avahi) that set SO_REUSEPORT; SO_REUSEADDR, set too,
// covers those that set only that. The syscall package has no SO_REUSEPORT
// for linux/amd64, so it comes from x/sys. Sharing does not split unicast:
// Linux gives a datagram sent straight to the host to only one of the sockets
// on the port (under SO_REUSEPORT one picked per sender among sockets of the
// same user; under SO_REUSEADDR alone, usually the one bound last), so it may
// reach the other program instead of VCRX, or VCRX instead of the other
// program. Multicast reaches every socket.
const ReusePort = unix.SO_REUSEPORT
