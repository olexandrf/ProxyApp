package internal

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"
)

// scriptedProber answers probes from a list of results and counts the calls.
type scriptedProber struct {
	mu      sync.Mutex
	results []error
	calls   int
	done    chan struct{}
}

func (p *scriptedProber) Probe(context.Context, string) (ProbeResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var err error
	if p.calls < len(p.results) {
		err = p.results[p.calls]
	}
	p.calls++
	if p.calls == len(p.results) {
		close(p.done)
	}
	if err != nil {
		return ProbeResult{}, err
	}
	return ProbeResult{IP: "203.0.113.1", Country: "us", Latency: 200 * time.Millisecond}, nil
}

func (p *scriptedProber) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func newTestService(t *testing.T, prober Prober) (*Service, *Checker) {
	t.Helper()
	m, _, _ := newTestManager(t)
	checker := NewChecker(DefaultHealthConfig(20))
	return &Service{
		Manager: m, Health: checker, Prober: prober, Clock: RealClock{},
		Log:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		HealthCountry: "us",
		ProbeEvery:    time.Hour, RecheckWhileDown: 10 * time.Millisecond, MinProbeGap: time.Millisecond,
	}, checker
}

// waitProbes waits until the prober has answered at least n checks.
func waitProbes(t *testing.T, p *scriptedProber, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for p.count() < n {
		if time.Now().After(deadline) {
			t.Fatalf("want %d checks, got %d", n, p.count())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestChecksAtStartupAndOnSchedule(t *testing.T) {
	prober := &scriptedProber{done: make(chan struct{})}
	svc, _ := newTestService(t, prober)
	svc.ProbeEvery = 15 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.Run(ctx)

	waitProbes(t, prober, 1) // startup
	waitProbes(t, prober, 4) // then on schedule
}

func TestFailedRequestTriggersCheck(t *testing.T) {
	prober := &scriptedProber{done: make(chan struct{})}
	svc, checker := newTestService(t, prober)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.Run(ctx)
	waitProbes(t, prober, 1) // startup

	time.Sleep(5 * time.Millisecond) // past MinProbeGap
	checker.ObservePassive(false, ReasonTimeout, 0, time.Now())
	waitProbes(t, prober, 2)
}

func TestFailuresRightAfterACheckShareIt(t *testing.T) {
	prober := &scriptedProber{done: make(chan struct{})}
	svc, checker := newTestService(t, prober)
	svc.MinProbeGap = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.Run(ctx)
	waitProbes(t, prober, 1) // startup

	checker.ObservePassive(false, ReasonTimeout, 0, time.Now())
	time.Sleep(50 * time.Millisecond)
	if n := prober.count(); n != 1 {
		t.Fatalf("a failure right after a check must not start another, got %d checks", n)
	}
}

func TestFailureRightAfterACheckIsCheckedOnceTheGapPasses(t *testing.T) {
	prober := &scriptedProber{done: make(chan struct{})}
	svc, checker := newTestService(t, prober)
	svc.MinProbeGap = 100 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.Run(ctx)
	waitProbes(t, prober, 1) // startup

	checker.ObservePassive(false, ReasonTimeout, 0, time.Now())
	checker.ObservePassive(false, ReasonTimeout, 0, time.Now())
	waitProbes(t, prober, 2) // long before the hourly schedule
	time.Sleep(150 * time.Millisecond)
	if n := prober.count(); n != 2 {
		t.Fatalf("both failures share one check, got %d checks", n)
	}
}

func TestRechecksFasterWhileDownThenBackToSchedule(t *testing.T) {
	down := errors.New("dial tcp: connection refused")
	// Three failed requests in a row (DownAfter), confirmed by a failed startup check, mark
	// the gateway down. Later checks succeed: re-checks run every RecheckWhileDown until it is up.
	prober := &scriptedProber{results: []error{down}, done: make(chan struct{})}
	svc, checker := newTestService(t, prober)
	for i := 0; i < 3; i++ {
		checker.ObservePassive(false, ReasonConnectFailed, 0, time.Now())
	}
	<-checker.ProbeRequests() // these failures predate the service
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.Run(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for checker.IsDown() || prober.count() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("gateway did not recover, %d checks", prober.count())
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond) // let a check already in flight finish
	recovered := prober.count()
	time.Sleep(60 * time.Millisecond) // several RecheckWhileDown intervals
	if n := prober.count(); n != recovered {
		t.Fatalf("once up, only the hourly schedule applies: %d then %d checks", recovered, n)
	}
}
