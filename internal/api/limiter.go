package api

import (
	"net"
	"net/http"
	"sync"
	"time"
)

type bucket struct {
	tokens float64
	last   time.Time
}

type limiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	buckets map[string]bucket
	now     func() time.Time
}

func newLimiter(perMinute, burst int) *limiter {
	return &limiter{
		rate: float64(perMinute) / 60, burst: float64(burst),
		buckets: map[string]bucket{}, now: time.Now,
	}
}

const maxLimiterBuckets = 4096

func (l *limiter) allow(key string) bool {
	if l == nil {
		return true
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buckets) >= maxLimiterBuckets {
		cutoff := now.Add(-10 * time.Minute)
		for candidate, entry := range l.buckets {
			if entry.last.Before(cutoff) {
				delete(l.buckets, candidate)
			}
		}
		// A burst of unique peers must not grow the map without bound. Drop
		// the oldest bucket when every entry is still warm.
		for len(l.buckets) >= maxLimiterBuckets {
			var oldest string
			var oldestAt time.Time
			for candidate, entry := range l.buckets {
				if oldest == "" || entry.last.Before(oldestAt) {
					oldest, oldestAt = candidate, entry.last
				}
			}
			delete(l.buckets, oldest)
		}
	}
	b, ok := l.buckets[key]
	if !ok {
		b = bucket{tokens: l.burst, last: now}
	}
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * l.rate
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
		b.last = now
	}
	if b.tokens < 1 {
		l.buckets[key] = b
		return false
	}
	b.tokens--
	l.buckets[key] = b
	return true
}

func peerKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	if r.RemoteAddr == "" {
		return "unknown"
	}
	return r.RemoteAddr
}
