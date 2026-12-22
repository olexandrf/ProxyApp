// Gateway: builds proxy URLs for the residential gateway and probes them.

package internal

import (
	"net/url"
	"strconv"
	"strings"
)

// ProxyURLBuilder renders proxy URLs from username templates.
//
// ProxyScrape encodes targeting in the username, e.g.
// USER-country-us-session-abc123-lifetime-60 (docs.proxyscrape.com, sticky sessions).
type ProxyURLBuilder struct {
	Gateway          string // host:port
	User             string
	Pass             string
	SessionTemplate  string
	RotatingTemplate string
	LifetimeMin      int
}

// SessionURL returns the sticky-session proxy URL for a session token ([a-z0-9]).
func (b ProxyURLBuilder) SessionURL(country, token string) string {
	return b.url(render(b.SessionTemplate, map[string]string{
		"user":         b.User,
		"country":      country,
		"session":      token,
		"lifetime_min": strconv.Itoa(b.LifetimeMin),
	}))
}

// RotatingURL returns a proxy URL without a session: a new exit IP per request.
// Health probes use it so they hold no session.
func (b ProxyURLBuilder) RotatingURL(country string) string {
	return b.url(render(b.RotatingTemplate, map[string]string{
		"user":    b.User,
		"country": country,
	}))
}

func (b ProxyURLBuilder) url(username string) string {
	return "http://" + url.UserPassword(username, b.Pass).String() + "@" + b.Gateway
}

func render(tpl string, vals map[string]string) string {
	pairs := make([]string, 0, len(vals)*2)
	for k, v := range vals {
		pairs = append(pairs, "{"+k+"}", v)
	}
	return strings.NewReplacer(pairs...).Replace(tpl)
}

// Redact hides the password in a proxy URL for logs and console output.
func Redact(proxyURL string) string {
	u, err := url.Parse(proxyURL)
	if err != nil || u.User == nil {
		return proxyURL
	}
	if _, has := u.User.Password(); has {
		u.User = url.UserPassword(u.User.Username(), "xxxxx")
	}
	return u.String()
}
