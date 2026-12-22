package internal

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBuilder(t *testing.T) {
	b := ProxyURLBuilder{Gateway: "rp.scrapegw.com:6060", User: "user", Pass: "p@ss",
		SessionTemplate:  "{user}-country-{country}-session-{session}-lifetime-{lifetime_min}",
		RotatingTemplate: "{user}-country-{country}", LifetimeMin: 60}

	got := b.SessionURL("us", "abc123")
	want := "http://user-country-us-session-abc123-lifetime-60:p%40ss@rp.scrapegw.com:6060"
	if got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
	if r := b.RotatingURL("de"); r != "http://user-country-de:p%40ss@rp.scrapegw.com:6060" {
		t.Fatalf("rotating: %s", r)
	}
	if red := Redact(got); strings.Contains(red, "p%40ss") || !strings.Contains(red, "xxxxx") {
		t.Fatalf("redact: %s", red)
	}
}

// fakeProxy acts as a plain-HTTP forward proxy that answers the echo request itself.
func fakeProxy(t *testing.T, wantUser string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimPrefix(r.Header.Get("Proxy-Authorization"), "Basic ")
		dec, _ := base64.StdEncoding.DecodeString(auth)
		if !strings.HasPrefix(string(dec), wantUser+":") {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		if r.URL.Host != "ipinfo.io" {
			t.Errorf("unexpected target %s", r.URL.Host)
		}
		w.Write([]byte(`{"ip":"203.0.113.5","country":"US","city":"x"}`))
	}))
}

func TestProbeOK(t *testing.T) {
	srv := fakeProxy(t, "good")
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	p := HTTPProber{EchoURL: "http://ipinfo.io/json", Timeout: 5 * time.Second}

	res, err := p.Probe(context.Background(), "http://good:pw@"+host)
	if err != nil {
		t.Fatal(err)
	}
	if res.IP != "203.0.113.5" || res.Country != "us" || res.Bytes == 0 {
		t.Fatalf("got %+v", res)
	}
}

func TestProbeAuthFailure(t *testing.T) {
	srv := fakeProxy(t, "good")
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	p := HTTPProber{EchoURL: "http://ipinfo.io/json", Timeout: 5 * time.Second}

	_, err := p.Probe(context.Background(), "http://bad:pw@"+host)
	if ErrorKind(err) != KindAuth {
		t.Fatalf("want auth_failed, got %v", err)
	}
}

func TestProbeConnectFailure(t *testing.T) {
	p := HTTPProber{EchoURL: "http://ipinfo.io/json", Timeout: 2 * time.Second}
	_, err := p.Probe(context.Background(), "http://u:p@127.0.0.1:1")
	if k := ErrorKind(err); k != KindConnect {
		t.Fatalf("want connect_failed, got %s (%v)", k, err)
	}
}

func TestParseEcho(t *testing.T) {
	cases := []struct{ body, ip, country string }{
		{`{"ip":"1.2.3.4","country":"DE"}`, "1.2.3.4", "DE"},
		{`{"query":"1.2.3.4","countryCode":"FR"}`, "1.2.3.4", "FR"},
		{"1.2.3.4\n", "1.2.3.4", ""},
		{`{"ip":"1.2.3.4","country":"Germany"}`, "1.2.3.4", ""},
	}
	for _, c := range cases {
		ip, country := parseEcho([]byte(c.body))
		if ip != c.ip || country != c.country {
			t.Errorf("%q: got %s %s", c.body, ip, country)
		}
	}
}
