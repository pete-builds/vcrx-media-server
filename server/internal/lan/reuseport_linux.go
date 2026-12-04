package lan

import "golang.org/x/sys/unix"

// ReusePort lets VCRX share a discovery port with another program on the host
// (Plex's DLNA, minidlna, avahi) that set SO_REUSEPORT; SO_REUSEADDR, set too,
// covers those that set only that. The syscall package has no SO_REUSEPORT
// for linux/amd64, so it comes from x/sys. Under SO_REUSEPORT, Linux spreads
// unicast datagrams over every socket on the port that belongs to the same
// user: if another program shares the port as VCRX's user, a packet sent
// straight to the host may reach either of them. One running as another
// user never shares its traffic with VCRX. Multicast reaches every socket.
const ReusePort = unix.SO_REUSEPORT
