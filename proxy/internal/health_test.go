package internal

import (
	"testing"
	"time"
)

// t0 is the shared start time of the fake clock in every test of the package.
var t0 = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

func TestBreakerDownTrialAndRecovery(t *testing.T) {
	c := NewChecker(DefaultHealthConfig(20))
	now := t0
	for i := 0; i < 3; i++ {
		c.ObservePassive(false, ReasonConnectFailed, 0, now)
	}
	if c.Snapshot().Status != StatusDown {
		t.Fatalf("want down after 3 failures, got %s", c.Snapshot().Status)
	}
	if ok, retry, code := c.AllowLease(now); ok || code != "endpoint_down" || retry != 10*time.Second {
		t.Fatalf("lease should be blocked: %v %s %s", ok, retry, code)
	}
	now = now.Add(10 * time.Second)
	if ok, _, _ := c.AllowLease(now); !ok {
		t.Fatal("one trial lease expected after TrialInterval")
	}
	if ok, _, _ := c.AllowLease(now); ok {
		t.Fatal("only one trial per interval")
	}
	// Hysteresis: two successes are not enough.
	c.ObservePassive(true, "", 400*time.Millisecond, now)
	c.ObservePassive(true, "", 400*time.Millisecond, now)
	if c.Snapshot().Status != StatusDown {
		t.Fatal("left down too early")
	}
	c.ObservePassive(true, "", 400*time.Millisecond, now)
	if c.Snapshot().Status == StatusDown {
		t.Fatal("still down after 3 successes")
	}
}

func TestDegradedOnFailureRate(t *testing.T) {
	c := NewChecker(DefaultHealthConfig(10))
	for i := 0; i < 10; i++ {
		ok := i%4 != 0 // 7 of 10 succeed, never 3 failures in a row
		c.ObservePassive(ok, ReasonTimeout, 300*time.Millisecond, t0)
	}
	if s := c.Snapshot(); s.Status != StatusDegraded {
		t.Fatalf("want degraded, got %s", s.Status)
	}
}

func TestOnlyGatewayFailuresRequestAProbe(t *testing.T) {
	c := NewChecker(DefaultHealthConfig(20))
	c.ObservePassive(true, "", 300*time.Millisecond, t0)
	select {
	case <-c.ProbeRequests():
		t.Fatal("a working request must not ask for a probe")
	default:
	}

	// Two failures in a row: one pending request, not two.
	c.ObservePassive(false, ReasonConnectFailed, 0, t0)
	c.ObservePassive(false, ReasonTimeout, 0, t0)
	<-c.ProbeRequests()
	select {
	case <-c.ProbeRequests():
		t.Fatal("pending probe requests must merge")
	default:
	}

	// The probe's own result never asks for another probe.
	c.RecordProbe(HealthSample{TS: t0, OK: false, Error: ReasonConnectFailed})
	select {
	case <-c.ProbeRequests():
		t.Fatal("a probe result must not request a probe")
	default:
	}
}
