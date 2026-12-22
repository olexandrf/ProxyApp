"""Turn a fetched page into an Outcome (taxonomy: docs/FLOW.md).

The worker reports facts; the Go service decides penalties.
"""

import re
from urllib.parse import urlsplit

from selectolax.lexbor import LexborHTMLParser as HTMLParser

from .models import Outcome

_SORRY_IP = re.compile(r"IP address:\s*([0-9a-fA-F:.]+)")


# The frame of a results page. It is there even when nothing was found.
_SERP = "#rso, #search, #topstuff"
_RESULTS = "#rso a h3, #search a h3"
_CAPTCHA = "#captcha-form, .g-recaptcha"
_CONSENT = 'form[action*="consent.google"]'
_ENABLE_JS = '[content*="/httpservice/retry/enablejs"], [href*="/httpservice/retry/enablejs"]'


def classify(status: int, final_url: str, body: str) -> Outcome:
    """Names what Google answered.

    A results page repeats the user's query in its title and text, so words such as
    "unusual traffic" prove nothing there. Results win over everything but the address and
    the status; blocks are recognised by elements, which a query cannot create, and by
    words only when the page is not a results page at all.
    """
    # Only the host and path: the query string holds what the user typed.
    address = urlsplit(final_url or "")
    if address.path.startswith("/sorry/") or status == 429:
        return Outcome.CAPTCHA
    if (address.hostname or "").startswith("consent.google."):
        return Outcome.CONSENT
    if address.path.startswith("/httpservice/retry/enablejs"):
        return Outcome.JS_CHALLENGE

    tree = HTMLParser(body or "")
    if status == 200 and tree.css_first(_RESULTS):
        return Outcome.OK
    if tree.css_first(_CAPTCHA):
        return Outcome.CAPTCHA
    if tree.css_first(_ENABLE_JS):
        return Outcome.JS_CHALLENGE
    if not tree.css_first(_SERP):
        if tree.css_first(_CONSENT):
            return Outcome.CONSENT
        low = (body or "")[:20000].lower()
        if "unusual traffic" in low:
            return Outcome.CAPTCHA
        if "enable javascript" in low:
            return Outcome.JS_CHALLENGE

    if status == 502:
        return Outcome.PROXY_ERROR  # gateway could not reach the target
    if status == 407:
        return Outcome.PROXY_AUTH
    if status >= 500:
        return Outcome.GOOGLE_5XX
    if status != 200:
        return Outcome.PARSE_FAILED
    return Outcome.OK  # the parser may still turn this into EMPTY or PARSE_FAILED


def sorry_ip(body: str) -> str | None:
    """Google's /sorry page shows the requesting IP: a free exit-IP observation."""
    m = _SORRY_IP.search(body or "")
    return m.group(1) if m else None


def classify_exception(exc: BaseException) -> Outcome:
    text = f"{type(exc).__name__}: {exc}".lower()
    # Chromium reports bad proxy credentials as ERR_INVALID_AUTH_CREDENTIALS / ERR_PROXY_AUTH*.
    if "407" in text or "proxy authentication" in text or "auth_credentials" in text or "err_proxy_auth" in text:
        return Outcome.PROXY_AUTH
    if "timed out" in text or "timeout" in text:
        return Outcome.TIMEOUT
    return Outcome.PROXY_ERROR


# Failures on our side of the wire: the request never got a verdict from Google.
_PROXY_SIDE = {Outcome.PROXY_ERROR, Outcome.PROXY_AUTH, Outcome.TIMEOUT}


def failure_code(outcomes: list[str]) -> str:
    """Error code for a request whose attempts all failed.

    Blame Google (upstream_blocked) only if at least one attempt got an answer from it;
    if every attempt failed at the proxy, the client gets proxy_unavailable (503, retryable).
    """
    if outcomes and all(Outcome(o) in _PROXY_SIDE for o in outcomes):
        return "proxy_unavailable"
    return "upstream_blocked"


def out_of_time_code(outcomes: list[str]) -> str:
    """Error code for a request that ran out of time before its attempts ran out.

    With many attempts allowed, the deadline is what usually ends a blocked search. It must
    still say that Google blocked it, not only that it was slow.
    """
    if outcomes and failure_code(outcomes) == "upstream_blocked":
        return "upstream_blocked"
    return "timeout"
