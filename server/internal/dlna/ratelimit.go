package dlna

import (
	"net/netip"
	"sync"
	"time"
)

// SSDP search limits. A search for ssdp:all is answered with six packets, so
// one device gets at most a burst of 8 searches and then 2 a second, and the
// whole LAN 64 and then 32 a second. A TV searches a handful of times when it
// opens its media list, far inside both.
const (
	perSourceBurst = 8
	perSourceRate  = 2.0
	globalBurst    = 64
	globalRate     = 32.0
	maxSources     = 1024
)

type bucket struct {
	tokens float64
	last   time.Time
}

func (b *bucket) refill(now time.Time, rate, burst float64) {
	b.tokens = min(burst, b.tokens+now.Sub(b.last).Seconds()*rate)
	b.last = now
}

// limiter is a token bucket per source address and one for everyone, so a
// flood of searches (spoofed or not) cannot turn the server into a reply
// cannon or starve the TVs that are really searching.
type limiter struct {
	mu     sync.Mutex
	now    func() time.Time
	global bucket
	per    map[netip.Addr]*bucket
}

func newLimiter() *limiter {
	return &limiter{now: time.Now, global: bucket{tokens: globalBurst}, per: map[netip.Addr]*bucket{}}
}

// allow takes one token from a's bucket and one from the global one, or
// neither.
func (l *limiter) allow(a netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if l.global.last.IsZero() {
		l.global.last = now
	}
	b := l.per[a]
	if b == nil {
		if len(l.per) >= maxSources {
			// Forget sources whose bucket has filled up again: they are
			// indistinguishable from new ones.
			for k, v := range l.per {
				if v.refill(now, perSourceRate, perSourceBurst); v.tokens >= perSourceBurst {
					delete(l.per, k)
				}
			}
			if len(l.per) >= maxSources {
				return false
			}
		}
		b = &bucket{tokens: perSourceBurst, last: now}
		l.per[a] = b
	}
	b.refill(now, perSourceRate, perSourceBurst)
	l.global.refill(now, globalRate, globalBurst)
	if b.tokens < 1 || l.global.tokens < 1 {
		return false
	}
	b.tokens--
	l.global.tokens--
	return true
}
