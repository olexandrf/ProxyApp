package internal

import (
	"time"
)

const statsWindow = 5 * time.Minute

type reportEvent struct {
	at      time.Time
	outcome Outcome
	latency time.Duration
	bytes   int64
}

type probeCounter struct {
	Count    int64 `json:"count"`
	Failures int64 `json:"failures"`
	Bytes    int64 `json:"bytes"`
}

// stats keeps a 5-minute window for the dashboard and lifetime counters for /metrics.
// Guarded by the Manager's lock.
type stats struct {
	reports   []reportEvent
	leases    []time.Time
	expired   []time.Time
	exhausted []time.Time
	blocked   []time.Time // lease refused by the gateway circuit breaker

	leasesTotal    int64
	expiredTotal   int64
	exhaustedTotal int64
	reportsTotal   map[Outcome]int64
	retiredTotal   map[string]int64
	probes         map[string]*probeCounter // "health": gateway health checks
}

func newStats() *stats {
	return &stats{
		reportsTotal: map[Outcome]int64{},
		retiredTotal: map[string]int64{},
		probes:       map[string]*probeCounter{"health": {}},
	}
}

func (s *stats) report(now time.Time, o Outcome, lat time.Duration, bytes int64) {
	s.reports = append(s.reports, reportEvent{now, o, lat, bytes})
	s.reportsTotal[o]++
}

func (s *stats) leased(now time.Time) {
	s.leases = append(s.leases, now)
	s.leasesTotal++
}

func (s *stats) leaseExpired(now time.Time) {
	s.expired = append(s.expired, now)
	s.expiredTotal++
}

func (s *stats) poolExhausted(now time.Time) {
	s.exhausted = append(s.exhausted, now)
	s.exhaustedTotal++
}

func (s *stats) unavailable(now time.Time) { s.blocked = append(s.blocked, now) }

func (s *stats) retired(reason string) { s.retiredTotal[reason]++ }

func (s *stats) probe(kind string, bytes int64, ok bool) {
	c := s.probes[kind]
	if c == nil {
		c = &probeCounter{}
		s.probes[kind] = c
	}
	c.Count++
	c.Bytes += bytes
	if !ok {
		c.Failures++
	}
}

func (s *stats) prune(now time.Time) {
	cut := now.Add(-statsWindow)
	i := 0
	for i < len(s.reports) && s.reports[i].at.Before(cut) {
		i++
	}
	s.reports = s.reports[i:]
	s.leases = pruneTimes(s.leases, cut)
	s.expired = pruneTimes(s.expired, cut)
	s.exhausted = pruneTimes(s.exhausted, cut)
	s.blocked = pruneTimes(s.blocked, cut)
}

func pruneTimes(ts []time.Time, cut time.Time) []time.Time {
	i := 0
	for i < len(ts) && ts[i].Before(cut) {
		i++
	}
	return ts[i:]
}

type Window struct {
	Leases         int             `json:"leases"`
	Outcomes       map[Outcome]int `json:"outcomes"`
	SuccessRate    *float64        `json:"success_rate"`
	P50MS          int64           `json:"p50_ms"`
	P95MS          int64           `json:"p95_ms"`
	LeasesExpired  int             `json:"leases_expired"`
	PoolExhausted  int             `json:"pool_exhausted"`
	GatewayBlocked int             `json:"gateway_blocked"`
	Bytes          int64           `json:"bytes"`
}

type Stats struct {
	ByState      map[State]int            `json:"by_state"`
	ByCountry    map[string]map[State]int `json:"by_country"`
	Window5m     Window                   `json:"window_5m"`
	PenalizedIPs int                      `json:"penalized_ips"`
	Probes       map[string]probeCounter  `json:"probes"`
	Totals       Totals                   `json:"totals"`
}

type Totals struct {
	Leases        int64             `json:"leases"`
	LeasesExpired int64             `json:"leases_expired"`
	PoolExhausted int64             `json:"pool_exhausted"`
	Reports       map[Outcome]int64 `json:"reports"`
	Retired       map[string]int64  `json:"retired"`
}

func (m *Manager) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clk.Now()
	m.sweepExpiredLocked(now)
	m.stats.prune(now)

	st := Stats{
		ByState:      map[State]int{},
		ByCountry:    map[string]map[State]int{},
		PenalizedIPs: m.ips.Len(),
		Probes:       map[string]probeCounter{},
		Totals: Totals{
			Leases: m.stats.leasesTotal, LeasesExpired: m.stats.expiredTotal,
			PoolExhausted: m.stats.exhaustedTotal,
			Reports:       copyMap(m.stats.reportsTotal), Retired: copyMap(m.stats.retiredTotal),
		},
	}
	for _, s := range m.sessions {
		st.ByState[s.State]++
		if st.ByCountry[s.Country] == nil {
			st.ByCountry[s.Country] = map[State]int{}
		}
		st.ByCountry[s.Country][s.State]++
	}
	for k, c := range m.stats.probes {
		st.Probes[k] = *c
	}

	w := Window{
		Leases: len(m.stats.leases), Outcomes: map[Outcome]int{},
		LeasesExpired: len(m.stats.expired), PoolExhausted: len(m.stats.exhausted),
		GatewayBlocked: len(m.stats.blocked),
	}
	var lat []time.Duration
	good, counted := 0, 0
	for _, e := range m.stats.reports {
		w.Outcomes[e.outcome]++
		w.Bytes += e.bytes
		counted++
		if e.outcome == OutcomeOK || e.outcome == OutcomeEmpty {
			good++
			lat = append(lat, e.latency)
		}
	}
	if counted > 0 {
		r := float64(good) / float64(counted)
		w.SuccessRate = &r
	}
	w.P50MS = Percentile(lat, 0.5).Milliseconds()
	w.P95MS = Percentile(lat, 0.95).Milliseconds()
	st.Window5m = w
	return st
}

func copyMap[K comparable, V any](in map[K]V) map[K]V {
	out := make(map[K]V, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
