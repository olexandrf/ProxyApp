package internal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// ProbeResult is what one check request through the proxy learned.
type ProbeResult struct {
	IP      string
	Country string // lower case, empty if the echo service does not report it
	Latency time.Duration
	Bytes   int64 // bytes sent and received on the wire, i.e. roughly what is billed
}

// Probe error kinds.
const (
	KindAuth        = "auth_failed"    // 407 from the gateway: bad credentials or no traffic left
	KindConnect     = "connect_failed" // gateway unreachable or could not reach the target
	KindTimeout     = "timeout"
	KindBadResponse = "bad_response" // echo answered, but not with an IP
)

type ProbeError struct {
	Kind string
	Err  error
}

func (e *ProbeError) Error() string { return e.Kind + ": " + e.Err.Error() }
func (e *ProbeError) Unwrap() error { return e.Err }

// ErrorKind returns the probe error kind, or "" for nil.
func ErrorKind(err error) string {
	if err == nil {
		return ""
	}
	var pe *ProbeError
	if errors.As(err, &pe) {
		return pe.Kind
	}
	return KindConnect
}

type Prober interface {
	Probe(ctx context.Context, proxyURL string) (ProbeResult, error)
}

// HTTPProber requests an IP echo service through the proxy.
//
// To keep traffic minimal the default echo URL is plain HTTP (no TLS handshake),
// keep-alives are off (one request per probe) and the body is capped at 4 KiB.
type HTTPProber struct {
	EchoURL string
	Timeout time.Duration
}

func (p HTTPProber) Probe(ctx context.Context, proxyURL string) (ProbeResult, error) {
	pu, err := url.Parse(proxyURL)
	if err != nil {
		return ProbeResult{}, &ProbeError{KindConnect, err}
	}
	var counted atomic.Int64
	dialer := &net.Dialer{Timeout: p.Timeout}
	tr := &http.Transport{
		Proxy:             http.ProxyURL(pu),
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := dialer.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return &countingConn{Conn: c, n: &counted}, nil
		},
		TLSHandshakeTimeout:   p.Timeout,
		ResponseHeaderTimeout: p.Timeout,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: p.Timeout}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.EchoURL, nil)
	if err != nil {
		return ProbeResult{}, &ProbeError{KindBadResponse, err}
	}
	req.Header.Set("Accept", "application/json, text/plain")

	start := time.Now()
	resp, err := client.Do(req)
	res := ProbeResult{Latency: time.Since(start)}
	if err != nil {
		res.Bytes = counted.Load()
		return res, classify(err)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	res.Latency = time.Since(start)
	res.Bytes = counted.Load()

	switch {
	case resp.StatusCode == http.StatusProxyAuthRequired:
		return res, &ProbeError{KindAuth, fmt.Errorf("gateway returned 407")}
	case resp.StatusCode == http.StatusBadGateway, resp.StatusCode == http.StatusServiceUnavailable,
		resp.StatusCode == http.StatusGatewayTimeout:
		return res, &ProbeError{KindConnect, fmt.Errorf("gateway returned %d", resp.StatusCode)}
	case resp.StatusCode != http.StatusOK:
		return res, &ProbeError{KindBadResponse, fmt.Errorf("echo returned %d", resp.StatusCode)}
	}

	ip, country := parseEcho(body)
	if net.ParseIP(ip) == nil {
		return res, &ProbeError{KindBadResponse, fmt.Errorf("no IP in echo response")}
	}
	res.IP, res.Country = ip, strings.ToLower(country)
	return res, nil
}

// parseEcho understands ipinfo.io/json ({ip, country}), ip-api.com ({query, countryCode})
// and plain-text echo services (api.ipify.org, ipinfo.io/ip).
func parseEcho(body []byte) (ip, country string) {
	var j struct {
		IP          string `json:"ip"`
		Query       string `json:"query"`
		Country     string `json:"country"`
		CountryCode string `json:"countryCode"`
	}
	if json.Unmarshal(body, &j) == nil {
		ip = j.IP
		if ip == "" {
			ip = j.Query
		}
		country = j.CountryCode
		if country == "" && len(j.Country) == 2 {
			country = j.Country
		}
		return ip, country
	}
	return strings.TrimSpace(string(body)), ""
}

func classify(err error) error {
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return &ProbeError{KindTimeout, err}
	}
	// For HTTPS targets a failed CONNECT surfaces as an error that carries the status text.
	if s := err.Error(); strings.Contains(s, "407") || strings.Contains(s, "Proxy Authentication Required") {
		return &ProbeError{KindAuth, err}
	}
	return &ProbeError{KindConnect, err}
}

type countingConn struct {
	net.Conn
	n *atomic.Int64
}

func (c *countingConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.n.Add(int64(n))
	return n, err
}

func (c *countingConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.n.Add(int64(n))
	return n, err
}
