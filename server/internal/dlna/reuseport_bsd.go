//go:build unix && !linux

package dlna

import "syscall"

const reusePort = syscall.SO_REUSEPORT
