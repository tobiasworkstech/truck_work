// Package ratelimit implements a per-remote-IP token bucket. Clean
// enough for a single gateway instance — when we shard horizontally
// we'll move the bucket store to Redis.
package ratelimit

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

type bucket struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// Limiter is a goroutine-safe, IP-keyed token-bucket store. Buckets
// auto-expire after `evictAfter` of inactivity so we don't grow
// unbounded under churn.
type Limiter struct {
	mu         sync.Mutex
	rps        rate.Limit
	burst      int
	evictAfter time.Duration
	buckets    map[string]*bucket
	trusted    []*net.IPNet // proxy CIDRs whose X-Forwarded-For we honor
}

// New builds a limiter. trusted is the set of proxy networks whose
// X-Forwarded-For header is believed; when empty (the default), XFF is
// ignored entirely and the immediate peer (RemoteAddr) is the key — so a
// direct client cannot spoof its way into unlimited fresh buckets.
func New(rps float64, burst int, trusted []*net.IPNet) *Limiter {
	return &Limiter{
		rps:        rate.Limit(rps),
		burst:      burst,
		evictAfter: 5 * time.Minute,
		buckets:    map[string]*bucket{},
		trusted:    trusted,
	}
}

// ParseCIDRs turns "10.0.0.0/8,172.16.0.0/12" into nets, skipping blanks
// and invalid entries. Used to read TRUSTED_PROXY_CIDRS at boot.
func ParseCIDRs(csv string) []*net.IPNet {
	var out []*net.IPNet
	for _, part := range strings.Split(csv, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if _, n, err := net.ParseCIDR(part); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// Allow returns true if `key` (typically a remote IP) is within budget.
// Allocates a fresh bucket the first time a key is seen.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{limiter: rate.NewLimiter(l.rps, l.burst)}
		l.buckets[key] = b
	}
	b.lastSeen = time.Now()
	return b.limiter.Allow()
}

// Middleware enforces the limiter. Returns 429 when the bucket is
// empty; sets a Retry-After hint of 1s.
func (l *Limiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := l.clientIP(r)
		if !l.Allow(key) {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// SweepLoop runs in the background, evicting stale buckets every
// minute. Run once from main; cancel via context.
func (l *Limiter) SweepLoop(stop <-chan struct{}) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			cutoff := time.Now().Add(-l.evictAfter)
			l.mu.Lock()
			for k, b := range l.buckets {
				if b.lastSeen.Before(cutoff) {
					delete(l.buckets, k)
				}
			}
			l.mu.Unlock()
		}
	}
}

// clientIP returns the rate-limit key: the real client IP.
//
// X-Forwarded-For is attacker-controlled and is honored ONLY when the
// immediate peer (RemoteAddr) is a configured trusted proxy. In that case
// we walk the header right-to-left and return the first address that is
// not itself a trusted proxy — entries a client prepends sit to the left
// of the genuine one, so they're never selected. With no trusted proxies
// (default), XFF is ignored and RemoteAddr is used, so a direct caller
// can't mint unlimited buckets by forging the header.
func (l *Limiter) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if !l.isTrusted(host) {
		return host
	}
	xff := r.Header.Get("X-Forwarded-For")
	if xff == "" {
		return host
	}
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		ip := strings.TrimSpace(parts[i])
		if ip != "" && !l.isTrusted(ip) {
			return ip
		}
	}
	return host
}

func (l *Limiter) isTrusted(ip string) bool {
	p := net.ParseIP(ip)
	if p == nil {
		return false
	}
	for _, n := range l.trusted {
		if n.Contains(p) {
			return true
		}
	}
	return false
}
