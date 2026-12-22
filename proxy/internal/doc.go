// Package internal is the whole proxy-service in one flat package: it hands out sticky
// residential proxy sessions to workers and decides what happens to a session after
// each attempt (docs/FLOW.md).
//
// Files are grouped by prefix:
//   - session_*: the pool (lease, report, cooldown, retirement, per-IP penalties, stats);
//   - health.go: gateway health and the lease circuit breaker;
//   - gateway_*: proxy URL templates and the IP-echo prober;
//   - router.go: the HTTP API; service.go: background loops (sweep, gateway health checks);
//   - config.go, dotenv.go: configuration;
//   - clock.go: real and fake clocks for tests.
package internal
