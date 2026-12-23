package internal

import (
	"crypto/rand"
	"io"
	"log/slog"
	"math/big"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

type PoolConfig struct {
	AllowedCountries []string
	LifetimeMin      int
	MaxAge           time.Duration
	MaxUses          int
	SafetyMargin     time.Duration
	MinUsefulLife    time.Duration
	MinReuseInterval time.Duration
	LeaseTTLDefault  time.Duration
	LeaseTTLMin      time.Duration
	LeaseTTLMax      time.Duration
	MaxStrikes       int
	PoolMax          int
	RetiredKeep      time.Duration // how long retired sessions stay listed
	LeaseRecordKeep  time.Duration // how long finished leases are kept for idempotent reports
	Policy           Policy
}

// URLBuilder renders a sticky-session proxy URL.
type URLBuilder interface {
	SessionURL(country, token string) string
}

// Gate is the gateway health circuit breaker (Checker).
type Gate interface {
	AllowLease(now time.Time) (bool, time.Duration, string)
	ObservePassive(ok bool, reason string, latency time.Duration, now time.Time)
	IsDown() bool
}

type Manager struct {
	mu       sync.Mutex
	cfg      PoolConfig
	clk      Clock
	urls     URLBuilder
	gate     Gate
	rnd      func() float64
	log      *slog.Logger
	allowed  map[string]bool
	sessions map[string]*Session
	leases   map[string]*leaseRecord
	ips      *ipTracker
	stats    *stats
}

func NewManager(cfg PoolConfig, clk Clock, urls URLBuilder, gate Gate) *Manager {
	allowed := map[string]bool{}
	for _, c := range cfg.AllowedCountries {
		allowed[c] = true
	}
	if cfg.LeaseTTLMin == 0 {
		cfg.LeaseTTLMin = 10 * time.Second
	}
	if cfg.LeaseTTLMax == 0 {
		cfg.LeaseTTLMax = 300 * time.Second
	}
	if cfg.RetiredKeep == 0 {
		cfg.RetiredKeep = 30 * time.Minute
	}
	if cfg.LeaseRecordKeep == 0 {
		cfg.LeaseRecordKeep = 10 * time.Minute
	}
	return &Manager{
		cfg: cfg, clk: clk, urls: urls, gate: gate,
		rnd:      mrand.Float64,
		log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		allowed:  allowed,
		sessions: map[string]*Session{},
		leases:   map[string]*leaseRecord{},
		ips:      newIPTracker(),
		stats:    newStats(),
	}
}

// SetRand replaces the jitter source (tests).
func (m *Manager) SetRand(f func() float64) { m.rnd = f }

// SetLogger sets where session lifecycle events (created, cooling, retired, lease
// expired) are logged. By default they are discarded.
func (m *Manager) SetLogger(log *slog.Logger) { m.log = log }

// ---------------------------------------------------------------- lease

func (m *Manager) LeaseSession(req LeaseRequest) (LeaseResponse, error) {
	country := strings.ToLower(strings.TrimSpace(req.Country))
	if !m.allowed[country] {
		return LeaseResponse{}, &APIError{Status: http.StatusBadRequest, Code: "invalid_country",
			Message: "country is not in ALLOWED_COUNTRIES"}
	}
	if req.WorkerID == "" || req.JobID == "" {
		return LeaseResponse{}, &APIError{Status: http.StatusBadRequest, Code: "invalid_request",
			Message: "worker_id and job_id are required"}
	}
	ttl := m.cfg.LeaseTTLDefault
	if req.TTLSec != 0 {
		ttl = time.Duration(req.TTLSec) * time.Second
		if ttl < m.cfg.LeaseTTLMin || ttl > m.cfg.LeaseTTLMax {
			return LeaseResponse{}, &APIError{Status: http.StatusBadRequest, Code: "invalid_request",
				Message: "ttl_sec is out of range"}
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clk.Now()
	m.sweepExpiredLocked(now)

	if ok, retry, code := m.gate.AllowLease(now); !ok {
		m.stats.unavailable(now)
		return LeaseResponse{}, &APIError{Status: http.StatusServiceUnavailable, Code: code,
			Message: "proxy gateway is unavailable", RetryAfter: retry}
	}

	excluded := map[string]bool{}
	for _, id := range req.ExcludeSessions {
		excluded[id] = true
	}

	s := m.pickIdleSessionLocked(country, ttl, excluded, now)
	if s == nil {
		if m.countAliveSessionsLocked(country) >= m.cfg.PoolMax {
			m.stats.poolExhausted(now)
			return LeaseResponse{}, &APIError{Status: http.StatusServiceUnavailable, Code: "pool_exhausted",
				Message:    "all sessions for this country are busy or cooling",
				RetryAfter: m.estimateRetryAfterLocked(country, now)}
		}
		// Sessions are free (a new id in the username), so create one on demand.
		s = m.createSessionLocked(country, StateIdle, now)
	} else {
		m.log.Debug("session picked from pool", "session", s.ID, "country", country,
			"uses", s.Uses, "exit_ip", s.ExitIP)
	}

	fresh := s.BornAt.IsZero()
	if fresh {
		s.BornAt = now
	}
	rec := &leaseRecord{
		ID: "l_" + randToken(12), SessionID: s.ID, WorkerID: req.WorkerID, JobID: req.JobID,
		Attempt: req.Attempt, IssuedAt: now, ExpiresAt: now.Add(ttl),
	}
	m.leases[rec.ID] = rec
	s.State, s.Reason = StateLeased, ""
	s.lease = rec
	s.Uses++
	s.LastLeasedAt = now
	m.stats.leased(now)

	resp := LeaseResponse{
		LeaseID: rec.ID, SessionID: s.ID, ProxyURL: s.ProxyURL, Country: s.Country,
		Fresh:          fresh,
		LeaseExpiresAt: rec.ExpiresAt, SessionExpiresAt: m.expiresAt(s, now),
	}
	if s.ExitIP != "" {
		ip := s.ExitIP
		resp.ExitIP = &ip
	}
	return resp, nil
}

func (m *Manager) pickIdleSessionLocked(country string, ttl time.Duration, excluded map[string]bool, now time.Time) *Session {
	var best *Session
	for _, s := range m.sessions {
		if s.State != StateIdle || s.Country != country || excluded[s.ID] {
			continue
		}
		if m.expiresAt(s, now).Sub(now) < ttl {
			continue
		}
		if !s.LastLeasedAt.IsZero() && now.Sub(s.LastLeasedAt) < m.cfg.MinReuseInterval {
			continue
		}
		if m.ips.Penalized(s.ExitIP, now) {
			continue
		}
		// Least recently used first spreads requests across IPs.
		if best == nil || s.LastLeasedAt.Before(best.LastLeasedAt) ||
			(s.LastLeasedAt.Equal(best.LastLeasedAt) && s.CreatedAt.Before(best.CreatedAt)) {
			best = s
		}
	}
	return best
}

func (m *Manager) countAliveSessionsLocked(country string) int {
	n := 0
	for _, s := range m.sessions {
		if s.Country == country && s.State != StateRetired {
			n++
		}
	}
	return n
}

// estimateRetryAfterLocked estimates when a session frees up: the nearest cooldown end or
// reuse-interval end, clamped to 1..5 s.
func (m *Manager) estimateRetryAfterLocked(country string, now time.Time) time.Duration {
	best := 5 * time.Second
	for _, s := range m.sessions {
		if s.Country != country {
			continue
		}
		var at time.Time
		switch s.State {
		case StateCooling:
			at = s.CooldownUntil
		case StateIdle:
			at = s.LastLeasedAt.Add(m.cfg.MinReuseInterval)
		case StateLeased:
			if s.lease != nil {
				at = s.lease.ExpiresAt
			}
		default:
			continue
		}
		if d := at.Sub(now); d < best {
			best = d
		}
	}
	if best < time.Second {
		best = time.Second
	}
	return best
}

func (m *Manager) createSessionLocked(country string, st State, now time.Time) *Session {
	tok := randToken(10)
	s := &Session{
		ID: "s_" + tok, Token: tok, Country: country,
		ProxyURL:  m.urls.SessionURL(country, tok),
		State:     st,
		CreatedAt: now,
	}
	m.sessions[s.ID] = s
	m.log.Info("session created", "session", s.ID, "country", country, "state", st,
		"proxy", Redact(s.ProxyURL))
	return s
}

// expiresAt is when the session stops being leased: lifetime minus a safety margin,
// capped by MaxAge, counted from the first request (worst case, the provider does not
// document it). An unborn session counts from now.
func (m *Manager) expiresAt(s *Session, now time.Time) time.Time {
	born := s.BornAt
	if born.IsZero() {
		born = now
	}
	life := time.Duration(m.cfg.LifetimeMin)*time.Minute - m.cfg.SafetyMargin
	if m.cfg.MaxAge > 0 && m.cfg.MaxAge < life {
		life = m.cfg.MaxAge
	}
	return born.Add(life)
}

// ---------------------------------------------------------------- report

func (m *Manager) ReportSession(leaseID string, req ReportRequest) (ReportResponse, error) {
	o := Outcome(req.Outcome)
	if !validOutcomes[o] {
		return ReportResponse{}, &APIError{Status: http.StatusBadRequest, Code: "invalid_outcome",
			Message: "unknown outcome"}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clk.Now()
	m.sweepExpiredLocked(now) // expire overdue leases first, so a late report is seen as late

	rec, ok := m.leases[leaseID]
	if !ok {
		return ReportResponse{}, &APIError{Status: http.StatusNotFound, Code: "lease_not_found",
			Message: "unknown or forgotten lease_id"}
	}
	if rec.done {
		r := rec.resp
		r.Duplicate = true
		return r, nil
	}

	latency := time.Duration(req.LatencyMS) * time.Millisecond
	if gwOK, reason, skip := gatewayFault(o); !skip {
		m.gate.ObservePassive(gwOK, reason, latency, now)
	}
	if o != OutcomeUnused {
		m.stats.report(now, o, latency, req.Bytes)
	}

	s := m.sessions[rec.SessionID]
	if s == nil { // retired and forgotten
		rec.done = true
		rec.resp = ReportResponse{SessionID: rec.SessionID, State: StateRetired, Lease: LeaseExpired}
		return rec.resp, nil
	}

	owns := s.lease == rec // this lease still holds the session
	leaseResult := LeaseReleased
	if !owns {
		leaseResult = LeaseExpired
	}

	s.Bytes += req.Bytes
	if o != OutcomeUnused && latency > 0 {
		s.latencies = append(s.latencies, latency)
		if len(s.latencies) > 16 {
			s.latencies = s.latencies[1:]
		}
	}
	if ip := strings.TrimSpace(req.ObservedIP); net.ParseIP(ip) != nil && ip != s.ExitIP {
		m.recordExitIPLocked(s, ip, now)
	}

	// A captcha burns the exit IP no matter whose lease it is now.
	if o == OutcomeCaptcha {
		m.ips.Penalize(s.ExitIP, now.Add(m.cfg.Policy.IPPenaltyCaptcha))
	}

	// js_challenge with keep_lease: the worker continues on the same session with a browser.
	if o == OutcomeJSChallenge && req.KeepLease && owns {
		rec.resp = m.buildReportResponseLocked(s, LeaseKept)
		return rec.resp, nil // lease stays open, not done
	}

	// Change the session state only if this lease holds it, or nobody does.
	mayChange := owns || s.State == StateIdle
	if owns {
		s.lease = nil
		s.State = StateIdle
	}
	if mayChange {
		switch {
		case o == OutcomeOK || o == OutcomeEmpty:
			s.Successes++
			s.Strikes, s.Captchas = 0, 0
		case penalized(o):
			gatewayDown := m.gate.IsDown()
			if gatewayDown && (o == OutcomeProxyError || o == OutcomeTimeout) {
				break // the gateway is down: do not blame the session
			}
			m.penalizeSessionLocked(s, o, now)
		}
	} else if o == OutcomeCaptcha {
		s.Captchas++ // remembered for the next decision on this session
	}

	rec.done = true
	rec.resp = m.buildReportResponseLocked(s, leaseResult)
	return rec.resp, nil
}

func (m *Manager) penalizeSessionLocked(s *Session, o Outcome, now time.Time) {
	s.Strikes++
	if o == OutcomeCaptcha {
		s.Captchas++
	}
	switch {
	case o == OutcomeGeoMismatch:
		m.retireSessionLocked(s, RetireGeoMismatch, now)
		return
	case o == OutcomeCaptcha && s.Captchas >= 2:
		m.retireSessionLocked(s, RetireCaptchaRepeat, now)
		return
	case o != OutcomeCaptcha && s.Strikes > m.cfg.MaxStrikes:
		m.retireSessionLocked(s, RetireStrikes, now)
		return
	}
	cd := m.cfg.Policy.Cooldown(o, s.Strikes, m.rnd)
	// Cooling only pays off if the session can still work afterwards; otherwise a
	// new session (free) is the better deal (docs/FLOW.md).
	if m.expiresAt(s, now).Sub(now) >= cd+m.cfg.MinUsefulLife {
		s.State, s.Reason = StateCooling, string(o)
		s.CooldownUntil = now.Add(cd)
		m.log.Info("session cooling", "session", s.ID, "outcome", o, "strikes", s.Strikes,
			"cooldown", cd.Round(time.Second).String())
		return
	}
	m.retireSessionLocked(s, RetireShortLife, now)
}

func (m *Manager) retireSessionLocked(s *Session, reason string, now time.Time) {
	if s.lease != nil {
		s.lease = nil
	}
	s.State, s.Reason = StateRetired, reason
	s.RetiredAt = now
	m.stats.retired(reason)
	m.log.Info("session retired", "session", s.ID, "country", s.Country, "reason", reason,
		"uses", s.Uses, "successes", s.Successes, "exit_ip", s.ExitIP)
}

// recordExitIPLocked records a changed exit IP: a new IP starts with a clean record.
func (m *Manager) recordExitIPLocked(s *Session, ip string, now time.Time) {
	if s.ExitIP != "" {
		s.Strikes, s.Captchas = 0, 0
	}
	m.log.Info("session exit ip", "session", s.ID, "previous_ip", s.ExitIP, "ip", ip)
	s.ExitIP = ip
}

func (m *Manager) buildReportResponseLocked(s *Session, lease string) ReportResponse {
	r := ReportResponse{SessionID: s.ID, State: s.State, Strikes: s.Strikes, Lease: lease}
	if s.Reason != "" {
		reason := s.Reason
		r.Reason = &reason
	}
	if s.State == StateCooling {
		t := s.CooldownUntil
		r.CooldownUntil = &t
	}
	return r
}

// ---------------------------------------------------------------- maintenance

// Sweep runs periodic housekeeping: expires overdue leases, ends cooldowns, retires
// sessions that are too old or used up, and forgets old records.
func (m *Manager) Sweep() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepExpiredLocked(m.clk.Now())
}

// RecordProbeCost counts traffic spent on gateway health probes.
func (m *Manager) RecordProbeCost(kind string, bytes int64, ok bool) {
	m.mu.Lock()
	m.stats.probe(kind, bytes, ok)
	m.mu.Unlock()
}

func (m *Manager) sweepExpiredLocked(now time.Time) {
	for id, s := range m.sessions {
		if s.lease != nil && !now.Before(s.lease.ExpiresAt) {
			m.log.Warn("lease expired without a report", "lease", s.lease.ID, "session", s.ID,
				"worker", s.lease.WorkerID, "job", s.lease.JobID)
			s.lease.expired = true
			s.lease = nil
			s.State = StateIdle
			m.stats.leaseExpired(now)
		}
		switch s.State {
		case StateCooling:
			if !now.Before(s.CooldownUntil) {
				s.State, s.Reason = StateIdle, ""
				m.log.Info("session cooldown over", "session", s.ID, "state", StateIdle)
			}
		case StateIdle:
			if !s.BornAt.IsZero() && m.expiresAt(s, now).Sub(now) < m.cfg.LeaseTTLDefault {
				m.retireSessionLocked(s, RetireMaxAge, now)
			} else if m.cfg.MaxUses > 0 && s.Uses >= m.cfg.MaxUses {
				m.retireSessionLocked(s, RetireMaxUses, now)
			}
		case StateRetired:
			if now.Sub(s.RetiredAt) > m.cfg.RetiredKeep {
				delete(m.sessions, id)
			}
		}
	}
	for id, rec := range m.leases {
		if now.Sub(rec.ExpiresAt) > m.cfg.LeaseRecordKeep {
			delete(m.leases, id)
		}
	}
	m.ips.Prune(now)
}

// ---------------------------------------------------------------- views

type LeaseHolder struct {
	WorkerID string `json:"worker_id"`
	JobID    string `json:"job_id"`
}

type SessionView struct {
	ID               string       `json:"id"`
	Country          string       `json:"country"`
	State            State        `json:"state"`
	Reason           *string      `json:"reason"`
	ExitIP           *string      `json:"exit_ip"`
	CreatedAt        time.Time    `json:"created_at"`
	BornAt           *time.Time   `json:"born_at"`
	SessionExpiresAt time.Time    `json:"session_expires_at"`
	RemainingLifeSec int64        `json:"remaining_life_sec"`
	LastUsedAt       *time.Time   `json:"last_used_at"`
	Uses             int          `json:"uses"`
	Successes        int          `json:"successes"`
	Strikes          int          `json:"strikes"`
	CooldownUntil    *time.Time   `json:"cooldown_until"`
	LeasedBy         *LeaseHolder `json:"leased_by"`
	LeaseExpiresAt   *time.Time   `json:"lease_expires_at"`
	P50MS            int64        `json:"p50_ms"`
	Bytes            int64        `json:"bytes"`
}

// SessionPage is one page of the session list, newest first. Total counts every session
// that matches the filter, on all pages; Next is nil on the last page.
type SessionPage struct {
	Items []SessionView
	Total int
	Next  *SessionCursor
}

// ListSessions returns up to limit sessions (all of them when limit <= 0) that match the
// filter, newest first, starting after the cursor when one is given.
func (m *Manager) ListSessions(state, country string, limit int, after *SessionCursor) SessionPage {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clk.Now()
	m.sweepExpiredLocked(now)

	sessions := sortedByCreated(m.sessions)
	page := SessionPage{Items: []SessionView{}}
	// Newest first: walk the oldest-first order backwards.
	for i := len(sessions) - 1; i >= 0; i-- {
		s := sessions[i]
		if (state != "" && string(s.State) != state) || (country != "" && s.Country != country) {
			continue
		}
		page.Total++
		if after != nil && !after.olderThan(s) {
			continue
		}
		if limit > 0 && len(page.Items) == limit {
			if page.Next == nil {
				last := page.Items[len(page.Items)-1]
				page.Next = &SessionCursor{CreatedAt: last.CreatedAt, ID: last.ID}
			}
			continue
		}
		page.Items = append(page.Items, m.sessionViewLocked(s, now))
	}
	return page
}

func (m *Manager) sessionViewLocked(s *Session, now time.Time) SessionView {
	exp := m.expiresAt(s, now)
	v := SessionView{
		ID: s.ID, Country: s.Country, State: s.State,
		CreatedAt: s.CreatedAt, SessionExpiresAt: exp,
		Uses: s.Uses, Successes: s.Successes, Strikes: s.Strikes, Bytes: s.Bytes,
		P50MS: Percentile(s.latencies, 0.5).Milliseconds(),
	}
	if s.State != StateRetired {
		if rem := exp.Sub(now); rem > 0 {
			v.RemainingLifeSec = int64(rem.Seconds())
		}
	}
	if s.Reason != "" {
		r := s.Reason
		v.Reason = &r
	}
	if s.ExitIP != "" {
		ip := s.ExitIP
		v.ExitIP = &ip
	}
	v.BornAt = timePtr(s.BornAt)
	v.LastUsedAt = timePtr(s.LastLeasedAt)
	if s.State == StateCooling {
		v.CooldownUntil = timePtr(s.CooldownUntil)
	}
	if s.lease != nil {
		v.LeasedBy = &LeaseHolder{WorkerID: s.lease.WorkerID, JobID: s.lease.JobID}
		v.LeaseExpiresAt = timePtr(s.lease.ExpiresAt)
	}
	return v
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func sortedByCreated(m map[string]*Session) []*Session {
	out := make([]*Session, 0, len(m))
	for _, s := range m {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

const tokenAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// randToken returns n random characters from [a-z0-9]: the dash separates username
// parameters at the provider, so it must not appear in a session id.
func randToken(n int) string {
	b := make([]byte, n)
	max := big.NewInt(int64(len(tokenAlphabet)))
	for i := range b {
		k, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic(err)
		}
		b[i] = tokenAlphabet[k.Int64()]
	}
	return string(b)
}
