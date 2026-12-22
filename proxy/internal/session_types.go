// Sessions: manages the pool of sticky proxy sessions: lease, report,
// cooldown, retirement and per-IP penalties (docs/FLOW.md §2, §4, §6).

package internal

import "time"

type State string

const (
	StateIdle    State = "idle"    // free to lease
	StateLeased  State = "leased"  // held by a worker
	StateCooling State = "cooling" // penalized until CooldownUntil, then idle again
	StateRetired State = "retired" // never leased again, kept a while for the dashboard
)

type Outcome string

const (
	OutcomeOK          Outcome = "ok"
	OutcomeEmpty       Outcome = "empty"
	OutcomeCaptcha     Outcome = "captcha"
	OutcomeJSChallenge Outcome = "js_challenge"
	OutcomeConsent     Outcome = "consent"
	OutcomeProxyError  Outcome = "proxy_error"
	OutcomeProxyAuth   Outcome = "proxy_auth"
	OutcomeTimeout     Outcome = "timeout"
	OutcomeGeoMismatch Outcome = "geo_mismatch"
	OutcomeGoogle5xx   Outcome = "google_5xx"
	OutcomeParseFailed Outcome = "parse_failed"
	OutcomeUnused      Outcome = "unused"
)

var validOutcomes = map[Outcome]bool{
	OutcomeOK: true, OutcomeEmpty: true, OutcomeCaptcha: true, OutcomeJSChallenge: true,
	OutcomeConsent: true, OutcomeProxyError: true, OutcomeProxyAuth: true, OutcomeTimeout: true,
	OutcomeGeoMismatch: true, OutcomeGoogle5xx: true, OutcomeParseFailed: true, OutcomeUnused: true,
}

// Retirement reasons (docs/FLOW.md §2.3).
const (
	RetireMaxAge        = "max_age"
	RetireMaxUses       = "max_uses"
	RetireShortLife     = "short_life"
	RetireCaptchaRepeat = "captcha_repeat"
	RetireStrikes       = "strikes"
	RetireGeoMismatch   = "geo_mismatch"
)

// Lease result values in a report response.
const (
	LeaseReleased = "released"
	LeaseExpired  = "expired"
	LeaseKept     = "kept"
)

type Session struct {
	ID       string // "s_" + Token
	Token    string // goes into the proxy username, [a-z0-9]
	Country  string
	ProxyURL string

	State         State
	Reason        string
	CreatedAt     time.Time
	BornAt        time.Time // first request through the session; lifetime counts from here
	LastLeasedAt  time.Time
	CooldownUntil time.Time
	RetiredAt     time.Time

	ExitIP string // learned from worker reports (Google's /sorry page shows it)

	Uses, Successes int
	Strikes         int // penalized outcomes in a row
	Captchas        int
	Bytes           int64
	latencies       []time.Duration

	lease *leaseRecord
}

type leaseRecord struct {
	ID        string
	SessionID string
	WorkerID  string
	JobID     string
	Attempt   int
	IssuedAt  time.Time
	ExpiresAt time.Time
	expired   bool
	done      bool
	resp      ReportResponse
}

type LeaseRequest struct {
	Country         string   `json:"country"`
	TTLSec          int      `json:"ttl_sec"`
	WorkerID        string   `json:"worker_id"`
	JobID           string   `json:"job_id"`
	Attempt         int      `json:"attempt"`
	ExcludeSessions []string `json:"exclude_sessions"`
}

type LeaseResponse struct {
	LeaseID          string    `json:"lease_id"`
	SessionID        string    `json:"session_id"`
	ProxyURL         string    `json:"proxy_url"`
	ExitIP           *string   `json:"exit_ip"`
	Country          string    `json:"country"`
	Fresh            bool      `json:"fresh"`
	LeaseExpiresAt   time.Time `json:"lease_expires_at"`
	SessionExpiresAt time.Time `json:"session_expires_at"`
}

type ReportRequest struct {
	Outcome    string `json:"outcome"`
	LatencyMS  int64  `json:"latency_ms"`
	HTTPStatus *int   `json:"http_status"`
	Detail     string `json:"detail"`
	Mode       string `json:"mode"`
	Bytes      int64  `json:"bytes"`
	ObservedIP string `json:"observed_ip"`
	// KeepLease with js_challenge: the worker retries the same session in a browser,
	// so the lease stays open and a second report follows.
	KeepLease bool `json:"keep_lease"`
}

type ReportResponse struct {
	SessionID     string     `json:"session_id"`
	State         State      `json:"state"`
	Reason        *string    `json:"reason"`
	CooldownUntil *time.Time `json:"cooldown_until,omitempty"`
	Strikes       int        `json:"strikes"`
	Lease         string     `json:"lease"`
	Duplicate     bool       `json:"duplicate"`
}

// APIError is an API-level error with an HTTP status and a stable code.
type APIError struct {
	Status     int
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *APIError) Error() string { return e.Code + ": " + e.Message }
