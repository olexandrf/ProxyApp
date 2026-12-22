// Health: tracks the residential gateway's health.
//
// It learns from worker reports (passive samples, free) and from active checks through
// the gateway (billed): on a schedule, right after a report that blames the gateway
// (connection, auth or timeout failure), and more often while down (see Service).
// Worker reports alone never mark the gateway down: a few slow pages look the same from
// there, and down stops every search. A failed check of our own has to confirm it.
// While the gateway is down it acts as a circuit breaker for leases, letting one
// trial lease through every TrialInterval so real traffic can prove recovery.

package internal

import (
	"sort"
	"sync"
	"time"
)

type HealthStatus string

const (
	StatusUnknown  HealthStatus = "unknown"
	StatusHealthy  HealthStatus = "healthy"
	StatusDegraded HealthStatus = "degraded"
	StatusDown     HealthStatus = "down"
)

// Reasons.
const (
	ReasonAuthFailed    = "auth_failed"
	ReasonConnectFailed = "connect_failed"
	ReasonTimeout       = "timeout"
	ReasonSlow          = "slow"
	ReasonGeoMismatch   = "geo_mismatch"
	ReasonBadResponse   = "bad_response"
)

const (
	SourcePassive = "passive" // derived from a worker report
	SourceActive  = "active"  // our own probe through the gateway
)

type HealthSample struct {
	TS        time.Time `json:"ts"`
	OK        bool      `json:"ok"`
	LatencyMS int64     `json:"latency_ms"`
	Source    string    `json:"source"`
	ExitIP    string    `json:"exit_ip,omitempty"`
	Country   string    `json:"country,omitempty"`
	Error     string    `json:"error,omitempty"`
}

type HealthConfig struct {
	Window        int           // samples used for success rate and p95
	MinSamples    int           // below this, only consecutive failures decide
	DownAfter     int           // consecutive failures, a failed probe among them, that switch to down
	UpAfter       int           // consecutive successes needed to leave down
	TrialInterval time.Duration // one trial lease per interval while down
	SlowP95       time.Duration // p95 above this means degraded
	HistorySize   int
}

func DefaultHealthConfig(window int) HealthConfig {
	if window < 5 {
		window = 5
	}
	return HealthConfig{
		Window: window, MinSamples: 5, DownAfter: 3, UpAfter: 3,
		TrialInterval: 10 * time.Second, SlowP95: 5 * time.Second, HistorySize: 50,
	}
}

type Checker struct {
	mu  sync.Mutex
	cfg HealthConfig

	samples []HealthSample // last cfg.Window samples
	history []HealthSample // last cfg.HistorySize samples, for the dashboard

	status      HealthStatus
	reason      string
	lastFail    string
	consecFail  int
	consecOK    int
	probeFailed bool // our own check failed and nothing has worked since
	lastProbe   time.Time
	lastCheck   time.Time
	lastError   string
	nextTrialAt time.Time

	probeRequests chan struct{} // a failed worker report asks for a gateway probe
}

func NewChecker(cfg HealthConfig) *Checker {
	return &Checker{cfg: cfg, status: StatusUnknown, probeRequests: make(chan struct{}, 1)}
}

// ProbeRequests delivers a signal each time a worker report blames the gateway.
// Signals that arrive while one is pending are merged into it.
func (c *Checker) ProbeRequests() <-chan struct{} { return c.probeRequests }

// AllowLease is the circuit breaker. While down it lets one trial lease through per
// TrialInterval; otherwise it reports how long to wait and why.
func (c *Checker) AllowLease(now time.Time) (bool, time.Duration, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.status != StatusDown {
		return true, 0, ""
	}
	if !now.Before(c.nextTrialAt) {
		c.nextTrialAt = now.Add(c.cfg.TrialInterval)
		return true, 0, ""
	}
	return false, c.nextTrialAt.Sub(now), "endpoint_down"
}

func (c *Checker) IsDown() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status == StatusDown
}

// ObservePassive records what a worker report says about the gateway.
// ok=false only for failures that point at the gateway (connection, auth, timeout);
// those also ask for an active probe to confirm.
func (c *Checker) ObservePassive(ok bool, reason string, latency time.Duration, now time.Time) {
	c.mu.Lock()
	c.addLocked(HealthSample{TS: now, OK: ok, LatencyMS: latency.Milliseconds(), Source: SourcePassive, Error: reason})
	c.mu.Unlock()
	if !ok {
		select {
		case c.probeRequests <- struct{}{}:
		default: // a probe is already requested
		}
	}
}

// RecordProbe records an active probe.
func (c *Checker) RecordProbe(s HealthSample) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s.Source = SourceActive
	c.lastProbe = s.TS
	c.probeFailed = !s.OK
	c.addLocked(s)
}

func (c *Checker) addLocked(s HealthSample) {
	c.lastCheck = s.TS
	if s.OK {
		c.consecOK++
		c.consecFail = 0
		c.probeFailed = false
	} else {
		c.consecFail++
		c.consecOK = 0
		c.lastFail = s.Error
		c.lastError = s.Error
	}
	c.samples = append(c.samples, s)
	if len(c.samples) > c.cfg.Window {
		c.samples = c.samples[len(c.samples)-c.cfg.Window:]
	}
	c.history = append(c.history, s)
	if len(c.history) > c.cfg.HistorySize {
		c.history = c.history[len(c.history)-c.cfg.HistorySize:]
	}
	c.updateLocked(s.TS)
}

func (c *Checker) updateLocked(now time.Time) {
	prev := c.status
	defer func() {
		if c.status == StatusDown && prev != StatusDown {
			c.nextTrialAt = now.Add(c.cfg.TrialInterval)
		}
	}()

	failing := c.consecFail >= c.cfg.DownAfter
	if failing && c.probeFailed {
		c.status, c.reason = StatusDown, c.lastFail
		return
	}
	if c.status == StatusDown && c.consecOK < c.cfg.UpAfter {
		return // hysteresis: stay down until enough successes in a row
	}
	if failing { // only workers say so; the probe they asked for will decide
		c.status, c.reason = StatusDegraded, c.lastFail
		return
	}
	if len(c.samples) < c.cfg.MinSamples {
		if c.consecOK > 0 {
			c.status, c.reason = StatusHealthy, ""
		}
		return
	}
	rate, _, p95 := c.ratesLocked()
	switch {
	case rate < 0.5 && c.probeFailed:
		c.status, c.reason = StatusDown, c.lastFail
	case rate < 0.9:
		c.status, c.reason = StatusDegraded, c.lastFail
	case p95 > c.cfg.SlowP95:
		c.status, c.reason = StatusDegraded, ReasonSlow
	default:
		c.status, c.reason = StatusHealthy, ""
	}
}

func (c *Checker) ratesLocked() (rate float64, p50, p95 time.Duration) {
	if len(c.samples) == 0 {
		return 0, 0, 0
	}
	var ok int
	var lat []time.Duration
	for _, s := range c.samples {
		if s.OK {
			ok++
			lat = append(lat, time.Duration(s.LatencyMS)*time.Millisecond)
		}
	}
	return float64(ok) / float64(len(c.samples)), Percentile(lat, 0.5), Percentile(lat, 0.95)
}

type HealthView struct {
	Status              HealthStatus   `json:"status"`
	Reason              *string        `json:"reason"`
	SuccessRate         *float64       `json:"success_rate"`
	P50MS               int64          `json:"p50_ms"`
	P95MS               int64          `json:"p95_ms"`
	LastCheckAt         *time.Time     `json:"last_check_at"`
	LastProbeAt         *time.Time     `json:"last_probe_at"`
	LastError           *string        `json:"last_error"`
	ConsecutiveFailures int            `json:"consecutive_failures"`
	History             []HealthSample `json:"history"`
}

func (c *Checker) Snapshot() HealthView {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := HealthView{
		Status:              c.status,
		ConsecutiveFailures: c.consecFail,
		History:             append([]HealthSample(nil), c.history...),
	}
	if c.reason != "" {
		r := c.reason
		v.Reason = &r
	}
	if len(c.samples) > 0 {
		rate, p50, p95 := c.ratesLocked()
		v.SuccessRate, v.P50MS, v.P95MS = &rate, p50.Milliseconds(), p95.Milliseconds()
	}
	if !c.lastCheck.IsZero() {
		t := c.lastCheck
		v.LastCheckAt = &t
	}
	if !c.lastProbe.IsZero() {
		t := c.lastProbe
		v.LastProbeAt = &t
	}
	if c.lastError != "" {
		e := c.lastError
		v.LastError = &e
	}
	if v.History == nil {
		v.History = []HealthSample{}
	}
	return v
}

// Percentile returns the q-quantile (0..1) of ds by nearest rank; 0 for an empty slice.
func Percentile(ds []time.Duration, q float64) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	i := int(q*float64(len(s))+0.5) - 1
	if i < 0 {
		i = 0
	}
	if i >= len(s) {
		i = len(s) - 1
	}
	return s[i]
}
