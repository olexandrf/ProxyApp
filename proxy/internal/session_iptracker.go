package internal

import "time"

// ipTracker remembers exit IPs that Google blocked. The provider may hand a burned
// IP to another session, so penalties are kept per IP as well as per session.
// Not safe for concurrent use: the Manager's lock guards it.
type ipTracker struct {
	until map[string]time.Time
}

func newIPTracker() *ipTracker { return &ipTracker{until: map[string]time.Time{}} }

func (t *ipTracker) Penalize(ip string, until time.Time) {
	if ip == "" {
		return
	}
	if cur, ok := t.until[ip]; !ok || until.After(cur) {
		t.until[ip] = until
	}
}

func (t *ipTracker) Penalized(ip string, now time.Time) bool {
	if ip == "" {
		return false
	}
	u, ok := t.until[ip]
	return ok && now.Before(u)
}

func (t *ipTracker) Prune(now time.Time) {
	for ip, u := range t.until {
		if !now.Before(u) {
			delete(t.until, ip)
		}
	}
}

func (t *ipTracker) Len() int { return len(t.until) }
