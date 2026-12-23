package internal

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

type stubGate struct {
	allow bool
	down  bool
}

func (g *stubGate) AllowLease(time.Time) (bool, time.Duration, string) {
	if g.allow {
		return true, 0, ""
	}
	return false, 7 * time.Second, "endpoint_down"
}
func (g *stubGate) ObservePassive(bool, string, time.Duration, time.Time) {}
func (g *stubGate) IsDown() bool                                          { return g.down }

func newTestManager(t *testing.T) (*Manager, *FakeClock, *stubGate) {
	t.Helper()
	clk := NewFakeClock(t0)
	gate := &stubGate{allow: true}
	urls := ProxyURLBuilder{Gateway: "gw:6060", User: "u", Pass: "p",
		SessionTemplate:  "{user}-country-{country}-session-{session}-lifetime-{lifetime_min}",
		RotatingTemplate: "{user}-country-{country}", LifetimeMin: 60}
	m := NewManager(PoolConfig{
		AllowedCountries: []string{"us", "de"},
		LifetimeMin:      60,
		MaxAge:           40 * time.Minute,
		MaxUses:          30,
		SafetyMargin:     2 * time.Minute,
		MinUsefulLife:    5 * time.Minute,
		MinReuseInterval: 10 * time.Second,
		LeaseTTLDefault:  60 * time.Second,
		MaxStrikes:       2,
		PoolMax:          3,
		Policy: Policy{
			CooldownProxyError: 30 * time.Second,
			CooldownTimeout:    60 * time.Second,
			CooldownCaptcha:    15 * time.Minute,
			IPPenaltyCaptcha:   30 * time.Minute,
		},
	}, clk, urls, gate)
	return m, clk, gate
}

func lease(t *testing.T, m *Manager, country string, exclude ...string) LeaseResponse {
	t.Helper()
	r, err := m.LeaseSession(LeaseRequest{Country: country, WorkerID: "w1", JobID: "j1", ExcludeSessions: exclude})
	if err != nil {
		t.Fatalf("lease: %v", err)
	}
	return r
}

func report(t *testing.T, m *Manager, leaseID string, o Outcome, ip string) ReportResponse {
	t.Helper()
	r, err := m.ReportSession(leaseID, ReportRequest{Outcome: string(o), LatencyMS: 900, ObservedIP: ip})
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	return r
}

func apiErr(t *testing.T, err error) *APIError {
	t.Helper()
	var e *APIError
	if !errors.As(err, &e) {
		t.Fatalf("want *Error, got %v", err)
	}
	return e
}

func TestLeaseCreatesSessionOnDemandAndReportIsIdempotent(t *testing.T) {
	m, _, _ := newTestManager(t)
	l := lease(t, m, "US")

	if !l.Fresh || l.ExitIP != nil {
		t.Fatalf("on-demand session should be fresh with an unknown IP: %+v", l)
	}
	tok := strings.TrimPrefix(l.SessionID, "s_")
	if !strings.Contains(l.ProxyURL, "u-country-us-session-"+tok+"-lifetime-60:p@gw:6060") {
		t.Fatalf("unexpected proxy URL %s", l.ProxyURL)
	}
	if want := t0.Add(40 * time.Minute); !l.SessionExpiresAt.Equal(want) {
		t.Fatalf("session expiry: got %s want %s (MaxAge caps lifetime)", l.SessionExpiresAt, want)
	}

	r := report(t, m, l.LeaseID, OutcomeOK, "")
	if r.State != StateIdle || r.Lease != LeaseReleased || r.Duplicate {
		t.Fatalf("ok report: %+v", r)
	}
	again := report(t, m, l.LeaseID, OutcomeCaptcha, "")
	if !again.Duplicate || again.State != StateIdle {
		t.Fatalf("second report must be a no-op duplicate: %+v", again)
	}
}

func TestValidation(t *testing.T) {
	m, _, _ := newTestManager(t)
	_, err := m.LeaseSession(LeaseRequest{Country: "xx", WorkerID: "w", JobID: "j"})
	if e := apiErr(t, err); e.Code != "invalid_country" || e.Status != http.StatusBadRequest {
		t.Fatalf("got %+v", e)
	}
	_, err = m.LeaseSession(LeaseRequest{Country: "us"})
	if e := apiErr(t, err); e.Code != "invalid_request" {
		t.Fatalf("got %+v", e)
	}
	_, err = m.ReportSession("l_nope", ReportRequest{Outcome: "ok"})
	if e := apiErr(t, err); e.Code != "lease_not_found" || e.Status != http.StatusNotFound {
		t.Fatalf("got %+v", e)
	}
	l := lease(t, m, "us")
	_, err = m.ReportSession(l.LeaseID, ReportRequest{Outcome: "weird"})
	if e := apiErr(t, err); e.Code != "invalid_outcome" {
		t.Fatalf("got %+v", e)
	}
}

func TestReuseIntervalAndLeastRecentlyUsed(t *testing.T) {
	m, clk, _ := newTestManager(t)
	a := lease(t, m, "us")
	report(t, m, a.LeaseID, OutcomeOK, "")

	clk.Advance(time.Second)
	b := lease(t, m, "us")
	if b.SessionID == a.SessionID {
		t.Fatal("session reused inside MinReuseInterval")
	}
	report(t, m, b.LeaseID, OutcomeOK, "")

	clk.Advance(11 * time.Second)
	c := lease(t, m, "us")
	if c.SessionID != a.SessionID {
		t.Fatalf("want least recently used %s, got %s", a.SessionID, c.SessionID)
	}
}

func TestCaptchaCoolsWhenEnoughLifeRemains(t *testing.T) {
	m, clk, _ := newTestManager(t)
	l := lease(t, m, "us")
	clk.Advance(10 * time.Minute) // remaining 30m >= 15m cooldown + 5m useful

	r := report(t, m, l.LeaseID, OutcomeCaptcha, "203.0.113.7")
	if r.State != StateCooling || r.Reason == nil || *r.Reason != "captcha" {
		t.Fatalf("want cooling, got %+v", r)
	}
	if want := clk.Now().Add(15 * time.Minute); !r.CooldownUntil.Equal(want) {
		t.Fatalf("cooldown until %s, want %s", r.CooldownUntil, want)
	}

	// After the cooldown the session is idle again.
	clk.Advance(15 * time.Minute)
	m.Sweep()
	items := m.ListSessions("", "", 0, nil).Items
	if items[0].State != StateIdle {
		t.Fatalf("want idle after cooldown, got %s", items[0].State)
	}

	// Its IP is still penalized (30m), so a lease must not hand it out.
	next := lease(t, m, "us")
	if next.SessionID == l.SessionID {
		t.Fatal("session with a penalized exit IP was leased")
	}
}

func TestCaptchaRetiresWhenLifeIsShort(t *testing.T) {
	m, clk, _ := newTestManager(t)
	first := lease(t, m, "us")
	report(t, m, first.LeaseID, OutcomeOK, "")
	clk.Advance(25 * time.Minute) // remaining 15m < 15m + 5m
	l := lease(t, m, "us")
	if l.SessionID != first.SessionID {
		t.Fatal("expected the same session")
	}

	r := report(t, m, l.LeaseID, OutcomeCaptcha, "")
	if r.State != StateRetired || *r.Reason != RetireShortLife {
		t.Fatalf("want retired short_life, got %+v", r)
	}
}

func TestSecondCaptchaRetires(t *testing.T) {
	m, clk, _ := newTestManager(t)
	l := lease(t, m, "us")
	report(t, m, l.LeaseID, OutcomeCaptcha, "")
	clk.Advance(15 * time.Minute)
	m.Sweep()

	l2 := lease(t, m, "us")
	if l2.SessionID != l.SessionID {
		t.Fatalf("expected the cooled session back, got %s", l2.SessionID)
	}
	r := report(t, m, l2.LeaseID, OutcomeCaptcha, "")
	if r.State != StateRetired || *r.Reason != RetireCaptchaRepeat {
		t.Fatalf("want captcha_repeat, got %+v", r)
	}
}

func TestProxyErrorBacksOffThenRetiresOnStrikes(t *testing.T) {
	m, clk, _ := newTestManager(t)
	l := lease(t, m, "us")
	want := []time.Duration{30 * time.Second, 60 * time.Second}
	for i, cd := range want {
		r := report(t, m, l.LeaseID, OutcomeProxyError, "")
		if r.State != StateCooling || !r.CooldownUntil.Equal(clk.Now().Add(cd)) {
			t.Fatalf("strike %d: want cooling %s, got %+v", i+1, cd, r)
		}
		clk.Advance(cd)
		m.Sweep()
		l = lease(t, m, "us")
	}
	r := report(t, m, l.LeaseID, OutcomeProxyError, "")
	if r.State != StateRetired || *r.Reason != RetireStrikes {
		t.Fatalf("third strike: want retired strikes, got %+v", r)
	}
}

func TestOKResetsStrikes(t *testing.T) {
	m, clk, _ := newTestManager(t)
	l := lease(t, m, "us")
	report(t, m, l.LeaseID, OutcomeTimeout, "")
	clk.Advance(time.Minute)
	m.Sweep()
	l = lease(t, m, "us")
	if r := report(t, m, l.LeaseID, OutcomeOK, ""); r.Strikes != 0 {
		t.Fatalf("ok must reset strikes, got %d", r.Strikes)
	}
}

func TestNoStrikeWhileGatewayDown(t *testing.T) {
	m, _, gate := newTestManager(t)
	l := lease(t, m, "us")
	gate.down = true
	r := report(t, m, l.LeaseID, OutcomeProxyError, "")
	if r.State != StateIdle || r.Strikes != 0 {
		t.Fatalf("gateway down: session must not be blamed, got %+v", r)
	}
}

func TestGatewayBreakerBlocksLeases(t *testing.T) {
	m, _, gate := newTestManager(t)
	gate.allow = false
	_, err := m.LeaseSession(LeaseRequest{Country: "us", WorkerID: "w", JobID: "j"})
	e := apiErr(t, err)
	if e.Code != "endpoint_down" || e.Status != http.StatusServiceUnavailable || e.RetryAfter != 7*time.Second {
		t.Fatalf("got %+v", e)
	}
}

func TestLeaseExpiryAndLateReport(t *testing.T) {
	m, clk, _ := newTestManager(t)
	a := lease(t, m, "us")
	clk.Advance(61 * time.Second) // lease TTL 60s

	b := lease(t, m, "us")
	if b.SessionID != a.SessionID {
		t.Fatalf("expired lease should free the session, got another one")
	}
	late := report(t, m, a.LeaseID, OutcomeCaptcha, "")
	if late.Lease != LeaseExpired || late.State != StateLeased {
		t.Fatalf("late report must not touch the new lease: %+v", late)
	}
	r := report(t, m, b.LeaseID, OutcomeOK, "")
	if r.Lease != LeaseReleased || r.State != StateIdle {
		t.Fatalf("current lease report: %+v", r)
	}
	if st := m.Stats(); st.Totals.LeasesExpired != 1 {
		t.Fatalf("leases_expired = %d", st.Totals.LeasesExpired)
	}
}

func TestPoolExhausted(t *testing.T) {
	m, _, _ := newTestManager(t)
	for i := 0; i < 3; i++ {
		lease(t, m, "us")
	}
	_, err := m.LeaseSession(LeaseRequest{Country: "us", WorkerID: "w", JobID: "j"})
	e := apiErr(t, err)
	if e.Code != "pool_exhausted" || e.RetryAfter < time.Second || e.RetryAfter > 5*time.Second {
		t.Fatalf("got %+v", e)
	}
	// Another country has its own pool.
	lease(t, m, "de")
}

func TestExcludeSessions(t *testing.T) {
	m, clk, _ := newTestManager(t)
	a := lease(t, m, "us")
	report(t, m, a.LeaseID, OutcomeOK, "")
	clk.Advance(11 * time.Second)
	b := lease(t, m, "us", a.SessionID)
	if b.SessionID == a.SessionID {
		t.Fatal("excluded session was leased")
	}
}

func TestJSChallengeKeepsLeaseInHTTPMode(t *testing.T) {
	m, _, _ := newTestManager(t)
	l := lease(t, m, "us")
	r, _ := m.ReportSession(l.LeaseID, ReportRequest{Outcome: "js_challenge", Mode: "http", KeepLease: true})
	if r.Lease != LeaseKept || r.State != StateLeased {
		t.Fatalf("want lease kept, got %+v", r)
	}
	r2 := report(t, m, l.LeaseID, OutcomeOK, "")
	if r2.Lease != LeaseReleased || r2.Duplicate {
		t.Fatalf("final report: %+v", r2)
	}
}

func TestMaxAgeRetiresIdleSession(t *testing.T) {
	m, clk, _ := newTestManager(t)
	l := lease(t, m, "us")
	report(t, m, l.LeaseID, OutcomeOK, "")
	clk.Advance(39*time.Minute + 30*time.Second) // < 60s (lease TTL) left
	m.Sweep()
	items := m.ListSessions("retired", "", 0, nil).Items
	if len(items) != 1 || *items[0].Reason != RetireMaxAge {
		t.Fatalf("want one session retired by max_age, got %+v", items)
	}
}

func TestSessionListPagesWithACursor(t *testing.T) {
	m, clk, _ := newTestManager(t)
	// Five sessions: three created at the same instant (the id breaks the tie), two later.
	var ids []string
	for range 3 {
		ids = append(ids, lease(t, m, "us", ids...).SessionID)
	}
	clk.Advance(time.Second)
	ids = append(ids, lease(t, m, "de").SessionID)
	clk.Advance(time.Second)
	ids = append(ids, lease(t, m, "de", ids[3]).SessionID)

	all := m.ListSessions("", "", 0, nil)
	if all.Total != 5 || len(all.Items) != 5 || all.Next != nil {
		t.Fatalf("want all 5 on one page, got %d of %d, next %v", len(all.Items), all.Total, all.Next)
	}

	var seen []string
	var after *SessionCursor
	var newest string
	for pages := 0; ; pages++ {
		page := m.ListSessions("", "", 2, after)
		if wantTotal := 5 + min(pages, 1); page.Total != wantTotal {
			t.Fatalf("page %d: total %d, want %d", pages+1, page.Total, wantTotal)
		}
		for _, s := range page.Items {
			seen = append(seen, s.ID)
		}
		if page.Next == nil {
			if pages != 2 {
				t.Fatalf("want 3 pages, got %d", pages+1)
			}
			break
		}
		// The cursor survives the trip through the URL.
		token := page.Next.Encode()
		if after, _ = DecodeSessionCursor(token); after == nil {
			t.Fatalf("cursor %q did not decode", token)
		}
		// A session created between pages goes to the front and does not shift the rest.
		if pages == 0 {
			clk.Advance(time.Second)
			newest = lease(t, m, "de", ids[3:]...).SessionID
		}
	}
	want := make([]string, 0, 5)
	for _, s := range all.Items {
		want = append(want, s.ID)
	}
	if strings.Join(seen, ",") != strings.Join(want, ",") {
		t.Fatalf("pages gave %v, want %v", seen, want)
	}

	de := m.ListSessions("", "de", 1, nil)
	if de.Total != 3 || len(de.Items) != 1 || de.Items[0].ID != newest || de.Next == nil {
		t.Fatalf("country filter: got %+v", de)
	}
	if _, err := DecodeSessionCursor("not a cursor"); err == nil {
		t.Fatal("a malformed cursor was accepted")
	}
}
