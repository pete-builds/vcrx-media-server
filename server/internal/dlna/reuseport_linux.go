package dlna

import "syscall"

// reusePort lets VCRX share UDP 1900 with another media server on the host
// (Plex's DLNA, minidlna) that set SO_REUSEPORT; SO_REUSEADDR, set too,
// covers those that set only that. Only sockets of the same user share
// unicast traffic under SO_REUSEPORT, so another program's searches are not
// split with this one.
const reusePort = syscall.SO_REUSEPORT
