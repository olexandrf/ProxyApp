"""The browser fetcher against a local site that behaves like Google. Needs Chromium (in the worker image)."""

import asyncio
import json
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlsplit

import pytest
from playwright.async_api import Error as PlaywrightError

from serp_worker.classify import classify
from serp_worker.fetch.browser import BrowserFetcher
from serp_worker.models import Outcome

RESULTS = '<div id="search"><div id="rso"><a href="https://a.example/"><h3>Result</h3></a></div></div>'
CONSENT = """<h1>Bevor Sie fortfahren</h1>
<form action="/consent.google.com/save" method="POST"><input type="hidden" name="set_eom" value="false">
  <button>Alle akzeptieren</button></form>
<form action="/consent.google.com/save" method="POST"><input type="hidden" name="set_eom" value="true">
  <button>Alle ablehnen</button></form>"""
ENCODED = (Path(__file__).parent / "fixtures" / "serp_goto_encoded.html").read_text()
SECOND_RESULT = '<div id="rso"><a href="https://b.example/"><h3>Late result</h3></a></div>'
DEAD_CONSENT = '<form action="/consent.google.com/save"><p>no button</p></form>'
# Writes what the page's scripts can see about the browser into the DOM, next to a result.
FINGERPRINT = (
    RESULTS
    + """<script>
document.write('<pre id="fp">' + JSON.stringify({
  ua: navigator.userAgent, webdriver: navigator.webdriver, languages: navigator.languages,
  chrome: typeof window.chrome, plugins: navigator.plugins.length,
  timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
  screen: [screen.width, screen.height], viewport: [innerWidth, innerHeight],
}) + '</pre>');
</script>"""
)


class FakeGoogle(BaseHTTPRequestHandler):
    """Both the site and the proxy in front of it: a proxied request carries the whole URL."""

    def log_message(self, *args):
        pass

    def reply(self, body: str = "", status: int = 200, **headers: str) -> None:
        self.send_response(status)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        for name, value in headers.items():
            self.send_header(name.replace("_", "-"), value)
        self.end_headers()
        self.wfile.write(body.encode())

    def do_GET(self):
        self.server.proxied.append(self.path.startswith("http://"))
        path = urlsplit(self.path).path
        self.server.cookies_seen.append(self.headers.get("Cookie") or "")
        self.server.headers_seen.append({k.lower(): v for k, v in self.headers.items()})
        if path.startswith("/de") and "SOCS=" not in self.server.cookies_seen[-1]:
            self.reply(CONSENT)
        elif path.startswith("/fingerprint"):
            self.reply(FINGERPRINT)
        elif path.startswith("/broken"):
            self.reply(DEAD_CONSENT)
        elif path.startswith("/encoded"):
            self.reply(ENCODED)
        elif path.startswith("/reload"):
            self.reply("<script>setTimeout(() => location.replace('/slow'), 100)</script>")
        elif path.startswith("/slow"):
            self.reply(RESULTS + " " * 100_000)
            self.wfile.flush()
            time.sleep(1)
            self.wfile.write(SECOND_RESULT.encode())
        else:
            self.reply(RESULTS, Set_Cookie="__Secure-ENID=abc; Path=/; Secure; HttpOnly; SameSite=Lax")

    def do_POST(self):
        form = self.rfile.read(int(self.headers["Content-Length"])).decode()
        self.server.answers.append(form)
        self.reply(status=303, Location="/de", Set_Cookie="SOCS=rejected; Path=/; Secure")


@pytest.fixture
def google():
    server = ThreadingHTTPServer(("127.0.0.1", 0), FakeGoogle)
    server.cookies_seen, server.answers, server.proxied, server.headers_seen = [], [], [], []
    threading.Thread(target=server.serve_forever, daemon=True).start()
    # Chromium treats localhost as a secure origin, so Secure cookies work without TLS.
    server.url = f"http://localhost:{server.server_port}"
    server.proxy_url = f"http://user:pass@127.0.0.1:{server.server_port}"
    yield server
    server.shutdown()
    server.server_close()


def run(scenario):
    async def with_browser():
        fetcher = BrowserFetcher()
        try:
            await fetcher.start()
        except PlaywrightError as e:
            pytest.skip(f"Chromium cannot start: {e.message.splitlines()[0]}")
        try:
            return await scenario(fetcher)
        finally:
            await fetcher.close()

    return asyncio.run(with_browser())


def test_secure_cookies_survive_reuse_of_the_session(google):
    async def scenario(fetcher):
        first, jar = await fetcher.fetch(google.url + "/us", google.proxy_url, [], 10, "en")
        second, _ = await fetcher.fetch(google.url + "/us", google.proxy_url, jar, 10, "en")
        return first, jar, second

    first, jar, second = run(scenario)
    assert first.error is None and second.error is None
    assert jar[0]["name"] == "__Secure-ENID" and jar[0]["secure"] and jar[0]["httpOnly"]
    assert "__Secure-ENID=abc" in google.cookies_seen[-1]
    assert google.proxied and all(google.proxied)


def test_refused_cookies_do_not_fail_the_attempt(google):
    broken = [{"name": "__Secure-ENID", "value": "abc", "domain": "localhost", "path": "/", "secure": False}]
    page, _ = run(lambda fetcher: fetcher.fetch(google.url + "/us", google.proxy_url, broken, 10, "en"))
    assert page.error is None and page.status == 200


def test_consent_is_declined_once_and_remembered(google):
    async def scenario(fetcher):
        first, jar = await fetcher.fetch(google.url + "/de", google.proxy_url, [], 10, "de")
        second, _ = await fetcher.fetch(google.url + "/de", google.proxy_url, jar, 10, "de")
        return first, second

    for page in run(scenario):
        assert classify(page.status, page.url, page.body) == Outcome.OK
    assert google.answers == ["set_eom=true"]


def test_unanswerable_consent_page_is_reported_as_consent(google):
    page, _ = run(lambda fetcher: fetcher.fetch(google.url + "/broken", google.proxy_url, [], 10, "de"))
    assert classify(page.status, page.url, page.body) == Outcome.CONSENT
    assert page.latency_ms < 5000  # the form itself counts as a settled page


def test_empty_block_above_the_results_does_not_hold_the_page(google):
    page, _ = run(lambda fetcher: fetcher.fetch(google.url + "/encoded", google.proxy_url, [], 10, "en"))
    assert classify(page.status, page.url, page.body) == Outcome.OK
    assert page.latency_ms < 4000  # the wait for a settled page would end at 5000


def test_page_is_read_only_when_all_of_it_has_arrived(google):
    page, _ = run(lambda fetcher: fetcher.fetch(google.url + "/reload", google.proxy_url, [], 10, "en"))
    assert "Late result" in page.body


def test_browser_looks_like_a_visitor_from_the_proxy_country(google):
    """Nothing in the headers or in what scripts can read gives the headless browser away."""
    page, _ = run(lambda fetcher: fetcher.fetch(google.url + "/fingerprint", google.proxy_url, [], 10, "en", gl="us"))
    assert page.error is None
    seen = json.loads(page.body.rsplit('<pre id="fp">', 1)[1].split("</pre>")[0])
    headers = google.headers_seen[-1]

    assert "Headless" not in headers["user-agent"] and "Chrome/" in headers["user-agent"]
    assert "Chromium" in headers["sec-ch-ua"] and "Headless" not in headers["sec-ch-ua"]
    assert headers["accept-language"] == "en-US,en;q=0.9"
    assert seen["ua"] == headers["user-agent"]
    assert seen["webdriver"] is False
    assert seen["chrome"] == "object" and seen["plugins"] > 0
    assert seen["languages"][0] == "en-US"
    assert seen["timezone"] == "America/New_York"
    assert seen["screen"] == [1920, 1080] and seen["viewport"] == [1920, 960]
