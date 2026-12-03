package dlna

// reusePort is unused on Linux, where SO_REUSEADDR is enough to share a UDP
// port and SO_REUSEPORT would spread one socket's unicast traffic over others.
const reusePort = 0
