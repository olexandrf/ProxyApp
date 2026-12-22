"""Cookies (NID, SOCS, SG_SS, ...) kept per proxy session in Redis.

A cookie jar earned on one exit IP is only valid on that IP, and the sticky session is
what pins the IP. Every attempt opens a fresh browser context, so the jar is what makes
the next request on the same session look like the same returning visitor.
"""

import json


class JarStore:
    def __init__(self, redis, key_tpl: str, ttl: int = 3600):
        self.redis, self.key_tpl, self.ttl = redis, key_tpl, ttl

    async def get(self, session_id: str) -> dict:
        raw = await self.redis.get(self.key_tpl.format(session=session_id))
        return json.loads(raw) if raw else {}

    async def put(self, session_id: str, cookies: dict) -> None:
        if cookies:
            await self.redis.set(self.key_tpl.format(session=session_id), json.dumps(cookies), ex=self.ttl)
