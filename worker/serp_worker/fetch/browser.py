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

from playwright.async_api import Browser, Playwright, Route, async_playwright

log = logging.getLogger("worker.browser")

BLOCKED_RESOURCES = {"image", "media", "font"}

# Any of these means the page has settled: results, a captcha or the "no results" block.
SETTLED_SELECTOR = "#search, #rso, #captcha-form, #topstuff"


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


async def block_heavy_resources(route: Route) -> None:
    if route.request.resource_type in BLOCKED_RESOURCES:
        await route.abort()
    else:
        await route.continue_()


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
            # Docker's small /dev/shm.
            self._browser = await self._playwright.chromium.launch(headless=True, args=["--disable-dev-shm-usage"])
            log.info("chromium %s started", self._browser.version)
            return self._browser

    async def fetch(self, url: str, proxy_url: str | None, cookies: dict, timeout: float, hl: str) -> tuple[Page, dict]:
        """Opens url through the proxy session, or directly when proxy_url is None (test jobs).

        Returns the page and the cookies it ended with.
        """
        start = time.monotonic()

        def elapsed_ms() -> int:
            return int((time.monotonic() - start) * 1000)

        browser = await self._running_browser()
        ctx = await browser.new_context(proxy=proxy_settings(proxy_url) if proxy_url else None, locale=hl)
        try:
            await ctx.route("**/*", block_heavy_resources)
            if cookies:
                domain = "." + (urlparse(url).hostname or "www.google.com").removeprefix("www.")
                jar = [{"name": k, "value": v, "domain": domain, "path": "/"} for k, v in cookies.items()]
                await ctx.add_cookies(jar)
            page = await ctx.new_page()
            resp = await page.goto(url, wait_until="domcontentloaded", timeout=timeout * 1000)
            with contextlib.suppress(Exception):
                await page.wait_for_selector(SETTLED_SELECTOR, timeout=max(1000, timeout * 500))
            body = await page.content()
            jar = {c["name"]: c["value"] for c in await ctx.cookies()}
            status = resp.status if resp else 0
            return Page(status, page.url, body, elapsed_ms(), len(body.encode())), jar
        except Exception as e:
            return Page(0, url, "", elapsed_ms(), 0, e), {}
        finally:
            with contextlib.suppress(Exception):
                await ctx.close()
