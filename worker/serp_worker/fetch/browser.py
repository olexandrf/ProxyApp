"""Fetches Google pages with headless Chromium (Playwright).

One Chromium process runs for the whole worker. Each attempt gets its own browser
context with the proxy session's address and cookies, so attempts never share an exit IP
or cookies, and closing the context frees everything the attempt used. Images, fonts and
media are not loaded: the parser needs only the DOM, and every byte goes through the
billed residential proxy.
"""

import asyncio
import contextlib
import logging
import time
from dataclasses import dataclass
from urllib.parse import unquote, urlparse

from playwright.async_api import Browser, BrowserContext, Playwright, Response, Route, async_playwright
from playwright.async_api import Page as BrowserPage

log = logging.getLogger("worker.browser")

BLOCKED_RESOURCES = {"image", "media", "font"}

# Google's cookie consent form ("Before you continue"), shown mostly to European IPs.
CONSENT_FORM = 'form[action*="consent.google"]'

# "Reject all" is the form with set_eom=true. It is as good as "Accept all" for us: either
# answer sets the SOCS cookie that stops the question. The fallback is the first button.
CONSENT_BUTTONS = (
    f'{CONSENT_FORM}:has(input[name="set_eom"][value="true"]) :is(button, input[type="submit"])',
    f'{CONSENT_FORM} :is(button, input[type="submit"])',
)

# Any of these means the page has settled: a result, a captcha, the "no results" block or the
# consent form. The bare #search, #rso and #topstuff prove nothing: on a results page #topstuff
# is there but empty, and the frame can arrive before the results do.
SETTLED_SELECTOR = f"#rso a h3, #search a h3, #captcha-form, #topstuff:not(:empty), {CONSENT_FORM}"

# Playwright reads a timeout of 0 as "no limit", so a spent budget still waits this long.
MIN_WAIT_MS = 500

# Chromium's new headless mode (channel="chromium") is the full browser without a window. The
# default headless shell is a separate build that announces itself: HeadlessChrome in the user
# agent and the sec-ch-ua header, navigator.webdriver true, no window.chrome, no plugins.
# AutomationControlled is what sets navigator.webdriver.
LAUNCH_ARGS = ["--disable-dev-shm-usage", "--disable-blink-features=AutomationControlled"]

# The time zone of a typical visitor from each proxy country (ALLOWED_COUNTRIES in Go).
# The exact exit city is not known, so US sessions get the most populous US time zone.
TIMEZONES = {"us": "America/New_York", "gb": "Europe/London", "de": "Europe/Berlin", "fr": "Europe/Paris"}

# A full HD screen. The page area is smaller than the screen, as under real browser bars.
SCREEN = {"width": 1920, "height": 1080}
VIEWPORT = {"width": 1920, "height": 960}


def user_agent(browser_version: str) -> str:
    """Chrome's user agent for this build, without the "Headless" that headless mode adds.

    Like real Chrome, it carries only the major version. Linux matches navigator.platform
    and the sec-ch-ua-platform header, which the user agent does not change.
    """
    major = browser_version.split(".")[0]
    return f"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/{major}.0.0.0 Safari/537.36"


def visitor_context(gl: str, hl: str, browser_version: str) -> dict:
    """Context options for a visitor from the proxy country: locale, time zone, screen, headers."""
    lang = hl.split("-")[0].lower() or "en"
    locale = hl if "-" in hl else f"{lang}-{gl.upper()}"
    return {
        "locale": locale,
        "timezone_id": TIMEZONES.get(gl.lower(), "UTC"),
        "screen": SCREEN,
        "viewport": VIEWPORT,
        "user_agent": user_agent(browser_version),
    }


def accept_language(locale: str) -> str:
    """What Chrome sends for one UI language: "en-US,en;q=0.9". Playwright sends the locale alone."""
    lang = locale.split("-")[0]
    return locale if lang == locale else f"{locale},{lang};q=0.9"


@dataclass
class Page:
    status: int
    url: str
    body: str
    latency_ms: int
    bytes: int
    error: BaseException | None = None


def proxy_settings(proxy_url: str) -> dict:
    """Splits a proxy URL into what Playwright expects: server, username, password."""
    u = urlparse(proxy_url)
    return {
        "server": f"{u.scheme}://{u.hostname}:{u.port}",
        "username": unquote(u.username or ""),
        "password": unquote(u.password or ""),
    }


def request_router(locale: str):
    """Blocks images, fonts and media, and sends Chrome's Accept-Language with everything else.

    The header has to be set here: the context's locale overrides extra_http_headers.
    """
    language = accept_language(locale)

    async def route_request(route: Route) -> None:
        if route.request.resource_type in BLOCKED_RESOURCES:
            await route.abort()
        else:
            await route.continue_(headers={**route.request.headers, "accept-language": language})

    return route_request


async def add_cookies(ctx: BrowserContext, cookies: list[dict]) -> None:
    """Restores a session's cookies. They only help, so a refused jar must not fail the attempt."""
    try:
        await ctx.add_cookies(cookies)
    except Exception as e:
        log.warning("saved cookies refused, continuing without them: %s", e)


async def wait_settled(page: BrowserPage, timeout_ms: float) -> None:
    """Waits for one of the known elements, then for the rest of the page's HTML."""
    start = time.monotonic()
    with contextlib.suppress(Exception):
        # "attached": by default Playwright waits for the first match to be visible, and one
        # hidden element would hold the page until the timeout.
        await page.wait_for_selector(SETTLED_SELECTOR, state="attached", timeout=timeout_ms)
        # Google may reload the page with a script, so the first result can show up while the
        # others are still on their way.
        left = max(MIN_WAIT_MS, timeout_ms - (time.monotonic() - start) * 1000)
        await page.wait_for_load_state("domcontentloaded", timeout=left)


async def on_consent_page(page: BrowserPage) -> bool:
    """True if Google asks for cookie consent instead of showing results.

    When the question is only a layer over the results, the results are already in the DOM
    and there is nothing to answer.
    """
    if await page.query_selector("#search, #rso, #topstuff"):
        return False
    return await page.query_selector(CONSENT_FORM) is not None


async def answer_consent(page: BrowserPage, timeout_ms: float) -> Response | None:
    """Declines optional cookies and follows Google back to the results.

    If that does not work, the page stays as it is and is classified as consent.
    """
    for selector in CONSENT_BUTTONS:
        button = await page.query_selector(selector)
        if button is None:
            continue
        try:
            async with page.expect_navigation(wait_until="domcontentloaded", timeout=timeout_ms) as navigation:
                await button.click(timeout=timeout_ms)
            log.info("consent page answered, now at %s", page.url)
            return await navigation.value
        except Exception as e:
            log.warning("consent page could not be answered: %s", e)
            return None
    log.warning("consent page has no button we know: %s", page.url)
    return None


class BrowserFetcher:
    """Owns the single Chromium process; relaunches it if it crashes."""

    def __init__(self) -> None:
        self._playwright: Playwright | None = None
        self._browser: Browser | None = None
        self._launch_lock = asyncio.Lock()

    async def start(self) -> None:
        await self._running_browser()

    async def close(self) -> None:
        if self._browser:
            with contextlib.suppress(Exception):
                await self._browser.close()
        if self._playwright:
            await self._playwright.stop()
        self._browser = self._playwright = None

    async def _running_browser(self) -> Browser:
        async with self._launch_lock:
            if self._browser and self._browser.is_connected():
                return self._browser
            if self._playwright is None:
                self._playwright = await async_playwright().start()
            # The proxy is set per context; --disable-dev-shm-usage keeps Chromium alive with
            # Docker's small /dev/shm. See LAUNCH_ARGS for the rest.
            self._browser = await self._playwright.chromium.launch(headless=True, channel="chromium", args=LAUNCH_ARGS)
            log.info("chromium %s started", self._browser.version)
            return self._browser

    async def fetch(
        self, url: str, proxy_url: str, cookies: list[dict], timeout: float, hl: str, gl: str = "us"
    ) -> tuple[Page, list[dict]]:
        """Opens url through the proxy session.

        timeout (seconds) covers the whole attempt: page load, consent and waiting for results.
        Returns the page and the cookies it ended with.
        """
        start = time.monotonic()

        def elapsed_ms() -> int:
            return int((time.monotonic() - start) * 1000)

        def left_ms() -> float:
            return max(MIN_WAIT_MS, timeout * 1000 - elapsed_ms())

        browser = await self._running_browser()
        options = visitor_context(gl, hl, browser.version)
        ctx = await browser.new_context(proxy=proxy_settings(proxy_url), **options)
        try:
            await ctx.route("**/*", request_router(options["locale"]))
            if cookies:
                await add_cookies(ctx, cookies)
            page = await ctx.new_page()
            resp = await page.goto(url, wait_until="domcontentloaded", timeout=timeout * 1000)
            await wait_settled(page, min(left_ms(), timeout * 500))
            if await on_consent_page(page):
                resp = await answer_consent(page, left_ms()) or resp
                await wait_settled(page, min(left_ms(), timeout * 500))
            body = await page.content()
            jar = [dict(c) for c in await ctx.cookies()]
            status = resp.status if resp else 0
            return Page(status, page.url, body, elapsed_ms(), len(body.encode())), jar
        except Exception as e:
            return Page(0, url, "", elapsed_ms(), 0, e), []
        finally:
            with contextlib.suppress(Exception):
                await ctx.close()
