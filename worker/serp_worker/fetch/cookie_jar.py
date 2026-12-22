"""Cookies (NID, SOCS, __Secure-ENID, ...) kept per proxy session in Redis.

A cookie jar earned on one exit IP is only valid on that IP, and the sticky session is
what pins the IP. Every attempt opens a fresh browser context, so the jar is what makes
the next request on the same session look like the same returning visitor.

Cookies are kept whole, as Playwright returns them. Chromium refuses a cookie named
__Secure-* or __Host-* that comes back without its secure flag, so name and value are
not enough. The jar is best effort: without Redis an attempt just starts with no cookies.
"""

import json
import logging

from redis.exceptions import RedisError

log = logging.getLogger("worker.cookies")


class JarStore:
    def __init__(self, redis, key_tpl: str, ttl: int = 3600):
        self.redis, self.key_tpl, self.ttl = redis, key_tpl, ttl

    async def get(self, session_id: str) -> list[dict]:
        try:
            raw = await self.redis.get(self.key_tpl.format(session=session_id))
        except (RedisError, OSError) as e:
            log.warning("cookies of session %s not loaded: %s", session_id, e)
            return []
        cookies = json.loads(raw) if raw else []
        # Older workers stored {name: value}; those jars expire within an hour.
        return cookies if isinstance(cookies, list) else []

    async def put(self, session_id: str, cookies: list[dict]) -> None:
        if not cookies:
            return
        try:
            await self.redis.set(self.key_tpl.format(session=session_id), json.dumps(cookies), ex=self.ttl)
        except (RedisError, OSError) as e:
            log.warning("cookies of session %s not saved: %s", session_id, e)
