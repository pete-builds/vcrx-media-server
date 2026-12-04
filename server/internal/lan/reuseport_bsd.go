//go:build unix && !linux

package lan

import "syscall"

// ReusePort lets VCRX share a discovery port with another program on the
// host, such as macOS's own mDNS responder.
const ReusePort = syscall.SO_REUSEPORT
