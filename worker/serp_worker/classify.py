"""Turn a fetched page into an Outcome (taxonomy: proxy/docs/FLOW.md §2.2).

The worker reports facts; the Go service decides penalties.
"""

import re

from .models import Outcome

_SORRY_IP = re.compile(r"IP address:\s*([0-9a-fA-F:.]+)")


def classify(status: int, final_url: str, body: str) -> Outcome:
    url = final_url or ""
    low = body[:20000].lower() if body else ""
    if (
        "/sorry/" in url
        or status == 429
        or "unusual traffic" in low
        or 'id="captcha-form"' in low
        or "id='captcha-form'" in low
        or "g-recaptcha" in low
    ):
        return Outcome.CAPTCHA
    if "consent.google." in url or "consent.google.com/save" in low:
        return Outcome.CONSENT
    if (
        "/httpservice/retry/enablejs" in url
        or "httpservice/retry/enablejs" in low
        or ("enable javascript" in low and "<h3" not in low)
    ):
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
