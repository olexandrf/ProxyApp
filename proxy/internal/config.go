// Config: reads the proxy-service configuration from environment variables.
// Names and defaults follow docs/FLOW.md §7.

package internal

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	ListenAddr string

	// Upstream residential gateway.
	Gateway            string
	User               string
	Pass               string
	UsernameTemplate   string // sticky session username
	RotatingTemplate   string // username for health probes without a session
	AllowedCountries   []string
	SessionLifetimeMin int
	SessionMaxAge      time.Duration
	SessionMaxUses     int
	SafetyMargin       time.Duration
	MinUsefulLife      time.Duration
	MinReuseInterval   time.Duration
	LeaseTTLDefault    time.Duration
	MaxStrikes         int
	CooldownProxyError time.Duration
	CooldownTimeout    time.Duration
	CooldownCaptcha    time.Duration
	IPPenaltyCaptcha   time.Duration
	PoolMaxPerCountry  int

	// Gateway probe: every minute, right after a request fails at the gateway, and
	// every 30 seconds while the gateway is down (see service.go).
	EchoURL       string
	ProbeTimeout  time.Duration
	HealthCountry string
	HealthWindow  int
}

func LoadConfig() (Config, error) {
	var errs []string
	e := &envReader{errs: &errs}

	c := Config{
		ListenAddr: e.str("LISTEN_ADDR", ":8090"),

		Gateway:            e.str("PROXY_GATEWAY", "rp.scrapegw.com:6060"),
		User:               e.str("PROXY_USER", ""),
		Pass:               e.str("PROXY_PASS", ""),
		UsernameTemplate:   e.str("PROXY_USERNAME_TEMPLATE", "{user}-country-{country}-session-{session}-lifetime-{lifetime_min}"),
		RotatingTemplate:   e.str("PROXY_ROTATING_USERNAME_TEMPLATE", "{user}-country-{country}"),
		AllowedCountries:   e.list("ALLOWED_COUNTRIES", "us,gb,de,fr"),
		SessionLifetimeMin: e.int("SESSION_LIFETIME_MIN", 60),
		SessionMaxAge:      e.dur("SESSION_MAX_AGE", 40*time.Minute),
		SessionMaxUses:     e.int("SESSION_MAX_USES", 30),
		SafetyMargin:       e.dur("SAFETY_MARGIN", 2*time.Minute),
		MinUsefulLife:      e.dur("MIN_USEFUL_LIFE", 5*time.Minute),
		MinReuseInterval:   e.dur("MIN_REUSE_INTERVAL", 10*time.Second),
		LeaseTTLDefault:    e.dur("LEASE_TTL_DEFAULT", 60*time.Second),
		MaxStrikes:         e.int("MAX_STRIKES", 2),
		CooldownProxyError: e.dur("COOLDOWN_PROXY_ERROR", 30*time.Second),
		CooldownTimeout:    e.dur("COOLDOWN_TIMEOUT", 60*time.Second),
		CooldownCaptcha:    e.dur("COOLDOWN_CAPTCHA", 15*time.Minute),
		IPPenaltyCaptcha:   e.dur("IP_PENALTY_CAPTCHA", 30*time.Minute),
		PoolMaxPerCountry:  e.int("POOL_MAX_PER_COUNTRY", 50),

		EchoURL:       e.str("PROBE_ECHO_URL", "http://ipinfo.io/json"),
		ProbeTimeout:  e.dur("PROBE_TIMEOUT", 10*time.Second),
		HealthCountry: strings.ToLower(e.str("HEALTH_COUNTRY", "us")),
		HealthWindow:  e.int("HEALTH_WINDOW", 20),
	}

	if c.User == "" || c.Pass == "" {
		errs = append(errs, "PROXY_USER and PROXY_PASS are required")
	}
	if c.SessionLifetimeMin < 1 || c.SessionLifetimeMin > 1440 {
		errs = append(errs, "SESSION_LIFETIME_MIN must be 1..1440 (ProxyScrape maximum)")
	}
	if !strings.Contains(c.UsernameTemplate, "{session}") {
		errs = append(errs, "PROXY_USERNAME_TEMPLATE must contain {session}")
	}
	if len(c.AllowedCountries) == 0 {
		errs = append(errs, "ALLOWED_COUNTRIES is empty")
	}
	if c.PoolMaxPerCountry < 1 {
		errs = append(errs, "POOL_MAX_PER_COUNTRY must be >= 1")
	}
	if len(errs) > 0 {
		return c, fmt.Errorf("config: %s", strings.Join(errs, "; "))
	}
	return c, nil
}

type envReader struct{ errs *[]string }

func (e *envReader) str(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func (e *envReader) int(key string, def int) int {
	v := e.str(key, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		*e.errs = append(*e.errs, fmt.Sprintf("%s: not an integer: %q", key, v))
		return def
	}
	return n
}

func (e *envReader) dur(key string, def time.Duration) time.Duration {
	v := e.str(key, "")
	if v == "" {
		return def
	}
	if v == "0" {
		return 0
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		*e.errs = append(*e.errs, fmt.Sprintf("%s: not a duration (e.g. 30s, 15m): %q", key, v))
		return def
	}
	return d
}

func (e *envReader) list(key, def string) []string {
	var out []string
	for _, p := range strings.Split(e.str(key, def), ",") {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}
