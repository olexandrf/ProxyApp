// Service runs the background work around the session pool.
//
// It has two separate responsibilities:
//
//   - keep session state moving even when workers are idle: expire abandoned leases,
//     release cooled sessions, and retire sessions the Manager no longer considers usable;
//   - check that the shared proxy gateway is working. These probes deliberately use a
//     rotating proxy URL, so they never create, lease, or consume a sticky session.
//
// The Manager owns all session state and applies the lifecycle rules. Service only makes
// sure that Manager.Sweep is called regularly and supplies gateway-health observations.

package internal

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

const (
	defaultSweepEvery       = 2 * time.Second
	defaultProbeEvery       = time.Minute
	defaultRecheckWhileDown = 30 * time.Second
	defaultMinProbeGap      = 10 * time.Second
	probeTimeout            = 15 * time.Second
)

type Service struct {
	Manager       *Manager
	Health        *Checker
	Prober        Prober
	URLs          ProxyURLBuilder
	Clock         Clock
	Log           *slog.Logger
	HealthCountry string

	// Session maintenance is run independently of API traffic. Manager.Sweep handles
	// expired leases, completed cooldowns, retirement, and old bookkeeping records.
	SweepEvery time.Duration // default 2s

	// Gateway probes are independent of sticky sessions. A failed worker report can
	// request a probe; MinProbeGap prevents a burst of reports from buying many probes.
	ProbeEvery       time.Duration // normal interval, default 1m
	RecheckWhileDown time.Duration // interval while the gateway is down, default 30s
	MinProbeGap      time.Duration // default 10s

	lastProbeAt time.Time // read and written only by gatewayHealthLoop
}

// Run starts the two independent maintenance loops and returns after ctx is cancelled.
func (s *Service) Run(ctx context.Context) {
	s.applyDefaults()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		s.sessionMaintenanceLoop(ctx)
	}()
	go func() {
		defer wg.Done()
		s.gatewayHealthLoop(ctx)
	}()
	wg.Wait()
}

func (s *Service) applyDefaults() {
	if s.SweepEvery == 0 {
		s.SweepEvery = defaultSweepEvery
	}
	if s.ProbeEvery == 0 {
		s.ProbeEvery = defaultProbeEvery
	}
	if s.RecheckWhileDown == 0 {
		s.RecheckWhileDown = defaultRecheckWhileDown
	}
	if s.MinProbeGap == 0 {
		s.MinProbeGap = defaultMinProbeGap
	}
}

// sessionMaintenanceLoop gives the session manager a chance to advance state without an
// incoming lease or report. It does not make network requests and does not create sessions.
func (s *Service) sessionMaintenanceLoop(ctx context.Context) {
	ticker := time.NewTicker(s.SweepEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Manager.Sweep()
		}
	}
}

// gatewayHealthLoop checks the shared gateway at startup and thereafter. It never probes
// a sticky session: session health is learned from worker reports, not paid probe traffic.
func (s *Service) gatewayHealthLoop(ctx context.Context) {
	s.ProbeGateway(ctx, "startup")
	requested := false // a failed report is waiting for MinProbeGap to pass
	for {
		interval, trigger := s.nextProbe()
		if requested {
			interval, trigger = min(interval, s.untilProbeAllowed()), "failed request"
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-s.Health.ProbeRequests():
			timer.Stop()
			if s.untilProbeAllowed() > 0 {
				requested = true // check as soon as the gap allows, once for all of them
				continue
			}
			trigger = "failed request"
		}
		requested = false
		s.ProbeGateway(ctx, trigger)
	}
}

func (s *Service) nextProbe() (interval time.Duration, trigger string) {
	if s.Health.IsDown() {
		return s.RecheckWhileDown, "gateway down"
	}
	return s.ProbeEvery, "schedule"
}

// untilProbeAllowed is how long to wait before MinProbeGap permits another probe.
func (s *Service) untilProbeAllowed() time.Duration {
	return max(0, s.MinProbeGap-s.Clock.Now().Sub(s.lastProbeAt))
}

// ProbeGateway sends one request through the gateway with a rotating IP. The URL has no
// session token, so this cannot hold, age, or otherwise affect a sticky session.
// trigger is recorded only to explain why this paid probe was made.
func (s *Service) ProbeGateway(ctx context.Context, reason string) HealthSample {
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	res, err := s.Prober.Probe(pctx, s.URLs.RotatingURL(s.HealthCountry))
	s.lastProbeAt = s.Clock.Now()
	smp := HealthSample{TS: s.Clock.Now(), OK: err == nil, LatencyMS: res.Latency.Milliseconds(),
		ExitIP: res.IP, Country: res.Country, Error: ErrorKind(err)}
	if err == nil && res.Country != "" && res.Country != s.HealthCountry {
		smp.OK, smp.Error = false, ReasonGeoMismatch
	}
	s.Health.RecordProbe(smp)
	s.Manager.RecordProbeCost("health", res.Bytes, smp.OK)
	s.Log.Info("gateway health check", "reason", reason, "ok", smp.OK, "latency_ms", smp.LatencyMS,
		"ip", res.IP, "country", res.Country, "bytes", res.Bytes, "error", smp.Error,
		"gateway_status", s.Health.Snapshot().Status)
	return smp
}
