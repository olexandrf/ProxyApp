// HTTP API: exposes the HTTP API described in docs/FLOW.md.

package internal

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Server struct {
	Manager *Manager
	Health  *Checker
	Log     *slog.Logger
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/leases", s.leaseSession)
	mux.HandleFunc("POST /v1/leases/{id}/report", s.reportSession)
	mux.HandleFunc("GET /v1/sessions", s.listSessions)
	mux.HandleFunc("GET /v1/stats", s.getStats)
	mux.HandleFunc("GET /v1/endpoint/health", s.getEndpointHealth)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /metrics", s.getMetrics)
	return s.logRequests(mux)
}

// leaseSession hands a sticky proxy session to a worker for one attempt.
func (s *Server) leaseSession(w http.ResponseWriter, r *http.Request) {
	var req LeaseRequest
	if !decode(w, r, &req) {
		return
	}
	s.Log.Info("lease requested",
		"worker", req.WorkerID, "job", req.JobID, "attempt", req.Attempt,
		"country", req.Country, "ttl_sec", req.TTLSec, "exclude_sessions", req.ExcludeSessions)

	resp, err := s.Manager.LeaseSession(req)
	if err != nil {
		s.Log.Warn("lease refused",
			"worker", req.WorkerID, "job", req.JobID, "attempt", req.Attempt, "error", err)
		s.fail(w, err)
		return
	}

	exitIP := ""
	if resp.ExitIP != nil {
		exitIP = *resp.ExitIP
	}
	s.Log.Info("lease granted",
		"worker", req.WorkerID, "job", req.JobID, "attempt", req.Attempt,
		"lease", resp.LeaseID, "session", resp.SessionID, "country", resp.Country,
		"proxy", Redact(resp.ProxyURL), "exit_ip", exitIP, "fresh", resp.Fresh,
		"lease_expires_at", resp.LeaseExpiresAt.Format(time.RFC3339),
		"session_expires_at", resp.SessionExpiresAt.Format(time.RFC3339))
	writeJSON(w, http.StatusOK, resp)
}

// reportSession records how an attempt on a leased session went and releases the lease.
func (s *Server) reportSession(w http.ResponseWriter, r *http.Request) {
	var req ReportRequest
	if !decode(w, r, &req) {
		return
	}
	leaseID := r.PathValue("id")
	httpStatus := 0
	if req.HTTPStatus != nil {
		httpStatus = *req.HTTPStatus
	}
	s.Log.Info("report received",
		"lease", leaseID, "outcome", req.Outcome, "mode", req.Mode, "http_status", httpStatus,
		"latency_ms", req.LatencyMS, "bytes", req.Bytes, "observed_ip", req.ObservedIP,
		"keep_lease", req.KeepLease, "detail", req.Detail)

	resp, err := s.Manager.ReportSession(leaseID, req)
	if err != nil {
		s.Log.Warn("report rejected", "lease", leaseID, "outcome", req.Outcome, "error", err)
		s.fail(w, err)
		return
	}

	attrs := []any{
		"lease", leaseID, "session", resp.SessionID, "outcome", req.Outcome,
		"lease_result", resp.Lease, "session_state", resp.State, "strikes", resp.Strikes,
		"duplicate", resp.Duplicate,
	}
	if resp.Reason != nil {
		attrs = append(attrs, "reason", *resp.Reason)
	}
	if resp.CooldownUntil != nil {
		attrs = append(attrs, "cooldown_until", resp.CooldownUntil.Format(time.RFC3339))
	}
	s.Log.Info("report applied", attrs...)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	after, err := DecodeSessionCursor(q.Get("cursor"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_cursor", "cursor must be a next_cursor value from an earlier page")
		return
	}
	page := s.Manager.ListSessions(q.Get("state"), strings.ToLower(q.Get("country")), limit, after)
	var next *string
	if page.Next != nil {
		token := page.Next.Encode()
		next = &token
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": page.Items, "total": page.Total, "next_cursor": next})
}

func (s *Server) getStats(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Manager.Stats())
}

func (s *Server) getEndpointHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Health.Snapshot())
}

// getMetrics writes a small Prometheus text exposition without external dependencies.
func (s *Server) getMetrics(w http.ResponseWriter, _ *http.Request) {
	st := s.Manager.Stats()
	h := s.Health.Snapshot()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	var b strings.Builder
	fmt.Fprintf(&b, "# TYPE proxy_sessions gauge\n")
	for _, k := range sortedKeys(st.ByState) {
		fmt.Fprintf(&b, "proxy_sessions{state=%q} %d\n", k, st.ByState[State(k)])
	}
	fmt.Fprintf(&b, "# TYPE proxy_leases_total counter\nproxy_leases_total %d\n", st.Totals.Leases)
	fmt.Fprintf(&b, "# TYPE proxy_leases_expired_total counter\nproxy_leases_expired_total %d\n", st.Totals.LeasesExpired)
	fmt.Fprintf(&b, "# TYPE proxy_pool_exhausted_total counter\nproxy_pool_exhausted_total %d\n", st.Totals.PoolExhausted)
	fmt.Fprintf(&b, "# TYPE proxy_reports_total counter\n")
	for _, k := range sortedKeys(st.Totals.Reports) {
		fmt.Fprintf(&b, "proxy_reports_total{outcome=%q} %d\n", k, st.Totals.Reports[Outcome(k)])
	}
	fmt.Fprintf(&b, "# TYPE proxy_probe_bytes_total counter\n")
	for _, k := range sortedKeys(st.Probes) {
		fmt.Fprintf(&b, "proxy_probe_bytes_total{kind=%q} %d\n", k, st.Probes[k].Bytes)
	}
	up := 1
	if h.Status == StatusDown {
		up = 0
	}
	fmt.Fprintf(&b, "# TYPE proxy_endpoint_up gauge\nproxy_endpoint_up %d\n", up)
	fmt.Fprintf(&b, "# TYPE proxy_penalized_ips gauge\nproxy_penalized_ips %d\n", st.PenalizedIPs)
	io.WriteString(w, b.String())
}

func sortedKeys[K ~string, V any](m map[K]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, string(k))
	}
	sort.Strings(out)
	return out
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	var se *APIError
	if errors.As(err, &se) {
		if se.RetryAfter > 0 {
			sec := int(math.Ceil(se.RetryAfter.Seconds()))
			w.Header().Set("Retry-After", strconv.Itoa(sec))
			writeJSON(w, se.Status, map[string]any{"error": se.Code, "message": se.Message,
				"retry_after_ms": se.RetryAfter.Round(time.Millisecond).Milliseconds()})
			return
		}
		writeErr(w, se.Status, se.Code, se.Message)
		return
	}
	s.Log.Error("internal error", "error", err)
	writeErr(w, http.StatusInternalServerError, "internal", "internal error")
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	if err := dec.Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": code, "message": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// statusRecorder remembers the status code a handler wrote.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// logRequests logs the route, status and duration of every API call. Polling routes
// (healthz, metrics, dashboard reads) are logged at debug level to keep the flow readable.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		level := slog.LevelDebug
		if r.Method != http.MethodGet {
			level = slog.LevelInfo
		}
		s.Log.Log(r.Context(), level, "http",
			"method", r.Method, "route", r.URL.Path, "status", rec.status,
			"duration_ms", time.Since(started).Milliseconds())
	})
}
