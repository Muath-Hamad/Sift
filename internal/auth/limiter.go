package auth

import (
	"sync"
	"time"
)

// Limiter is the login rate limiter from §11: after Max failures within
// Window from one IP, that IP is blocked for Window. In-memory; a restart
// clears it, which is acceptable for a single-admin LAN tool.
type Limiter struct {
	Max    int
	Window time.Duration
	Now    func() time.Time

	mu  sync.Mutex
	ips map[string]*ipState
}

type ipState struct {
	failures     []time.Time
	blockedUntil time.Time
}

// NewLimiter returns a limiter allowing max failures per window per IP.
func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{Max: max, Window: window, Now: time.Now, ips: map[string]*ipState{}}
}

// Blocked reports whether ip is currently blocked and for how much longer.
func (l *Limiter) Blocked(ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	st := l.ips[ip]
	if st == nil || !st.blockedUntil.After(now) {
		return false, 0
	}
	return true, st.blockedUntil.Sub(now)
}

// Fail records a failed attempt. It returns true when this failure is the
// one that triggers a block.
func (l *Limiter) Fail(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	l.prune(now)
	st := l.ips[ip]
	if st == nil {
		st = &ipState{}
		l.ips[ip] = st
	}
	st.failures = append(st.failures, now)
	if len(st.failures) >= l.Max {
		st.blockedUntil = now.Add(l.Window)
		st.failures = nil
		return true
	}
	return false
}

// Remaining is how many more failures ip can make before being blocked.
func (l *Limiter) Remaining(ip string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(l.Now())
	st := l.ips[ip]
	if st == nil {
		return l.Max
	}
	return l.Max - len(st.failures)
}

// Reset forgets ip's failures; called after a successful login.
func (l *Limiter) Reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.ips, ip)
}

// prune drops failures older than the window and forgets IPs with nothing
// left to remember, so the map stays bounded. Caller holds the lock.
func (l *Limiter) prune(now time.Time) {
	cutoff := now.Add(-l.Window)
	for ip, st := range l.ips {
		kept := st.failures[:0]
		for _, t := range st.failures {
			if t.After(cutoff) {
				kept = append(kept, t)
			}
		}
		st.failures = kept
		if len(st.failures) == 0 && !st.blockedUntil.After(now) {
			delete(l.ips, ip)
		}
	}
}
