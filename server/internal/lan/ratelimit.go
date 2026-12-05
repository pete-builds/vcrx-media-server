package lan

import (
	"net/netip"
	"sync"
	"time"
)

// Rates are a Limiter's buckets: each source gets PerSourceBurst answers and
// then PerSourceRate a second, and all sources together GlobalBurst and then
// GlobalRate a second. MaxSources caps how many sources are remembered.
type Rates struct {
	PerSourceBurst float64
	PerSourceRate  float64
	GlobalBurst    float64
	GlobalRate     float64
	MaxSources     int
}

type bucket struct {
	tokens float64
	last   time.Time
}

func (b *bucket) refill(now time.Time, rate, burst float64) {
	b.tokens = min(burst, b.tokens+now.Sub(b.last).Seconds()*rate)
	b.last = now
}

// Limiter is a token bucket per source address and one for everyone, so a
// flood of queries (spoofed or not) cannot turn the server into a reply
// cannon or starve the devices that are really asking.
type Limiter struct {
	r      Rates
	mu     sync.Mutex
	now    func() time.Time
	global bucket
	per    map[netip.Addr]*bucket
}

// NewLimiter makes a Limiter with full buckets.
func NewLimiter(r Rates) *Limiter {
	return &Limiter{r: r, now: time.Now, global: bucket{tokens: r.GlobalBurst}, per: map[netip.Addr]*bucket{}}
}

// SetClock replaces the clock, for tests.
func (l *Limiter) SetClock(now func() time.Time) {
	l.mu.Lock()
	l.now = now
	l.mu.Unlock()
}

// Allow takes one token from a's bucket and one from the global one, or
// neither.
func (l *Limiter) Allow(a netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if l.global.last.IsZero() {
		l.global.last = now
	}
	b := l.per[a]
	if b == nil {
		if len(l.per) >= l.r.MaxSources {
			// Forget sources whose bucket has filled up again: they are
			// indistinguishable from new ones.
			for k, v := range l.per {
				if v.refill(now, l.r.PerSourceRate, l.r.PerSourceBurst); v.tokens >= l.r.PerSourceBurst {
					delete(l.per, k)
				}
			}
			if len(l.per) >= l.r.MaxSources {
				return false
			}
		}
		b = &bucket{tokens: l.r.PerSourceBurst, last: now}
		l.per[a] = b
	}
	b.refill(now, l.r.PerSourceRate, l.r.PerSourceBurst)
	l.global.refill(now, l.r.GlobalRate, l.r.GlobalBurst)
	if b.tokens < 1 || l.global.tokens < 1 {
		return false
	}
	b.tokens--
	l.global.tokens--
	return true
}
