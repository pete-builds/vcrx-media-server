package dlna

import "golang.org/x/sys/unix"

// reusePort lets VCRX share UDP 1900 with another media server on the host
// (Plex's DLNA, minidlna) that set SO_REUSEPORT; SO_REUSEADDR, set too,
// covers those that set only that. The syscall package has no SO_REUSEPORT
// for linux/amd64, so it comes from x/sys. Under SO_REUSEPORT, Linux spreads
// unicast datagrams over every socket on the port that belongs to the same
// user: if another program shares UDP 1900 as VCRX's user, a search sent
// straight to the host may reach either of them. One running as another
// user never shares its traffic with VCRX.
const reusePort = unix.SO_REUSEPORT
