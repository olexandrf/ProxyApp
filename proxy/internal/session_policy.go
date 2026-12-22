package internal

import "time"

// Policy holds cooldown lengths (docs/FLOW.md §4.2).
type Policy struct {
	CooldownProxyError time.Duration // doubled on each further strike
	CooldownTimeout    time.Duration // doubled on each further strike
	CooldownCaptcha    time.Duration // first captcha only; a second one retires the session
	IPPenaltyCaptcha   time.Duration // how long a captcha'd exit IP is avoided
	Jitter             float64       // ±fraction, so cooled sessions do not return together
}

// Cooldown returns the cooldown for a penalized outcome, or 0 if the outcome is not penalized
// with a cooldown. strikes is the count including the current one.
func (p Policy) Cooldown(o Outcome, strikes int, rnd func() float64) time.Duration {
	var base time.Duration
	switch o {
	case OutcomeProxyError:
		base = backoff(p.CooldownProxyError, strikes)
	case OutcomeTimeout:
		base = backoff(p.CooldownTimeout, strikes)
	case OutcomeCaptcha:
		base = p.CooldownCaptcha
	default:
		return 0
	}
	if p.Jitter > 0 && rnd != nil {
		base = time.Duration(float64(base) * (1 + p.Jitter*(2*rnd()-1)))
	}
	return base
}

func backoff(base time.Duration, strikes int) time.Duration {
	if strikes < 1 {
		strikes = 1
	}
	if strikes > 6 {
		strikes = 6
	}
	return base * time.Duration(1<<(strikes-1))
}

// penalized reports whether an outcome is the session's fault.
func penalized(o Outcome) bool {
	switch o {
	case OutcomeCaptcha, OutcomeProxyError, OutcomeTimeout, OutcomeGeoMismatch:
		return true
	}
	return false
}

// gatewayFault reports whether an outcome says the gateway itself failed.
// Returns ok=false for gateway failures and the health reason; skip=true when the
// outcome says nothing about the gateway.
func gatewayFault(o Outcome) (ok bool, reason string, skip bool) {
	switch o {
	case OutcomeUnused:
		return false, "", true
	case OutcomeProxyError:
		return false, "connect_failed", false
	case OutcomeProxyAuth:
		return false, "auth_failed", false
	case OutcomeTimeout:
		return false, "timeout", false
	}
	// Any answer from Google, blocked or not, means the gateway delivered.
	return true, "", false
}
