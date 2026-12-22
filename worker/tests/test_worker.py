"""The worker loops and one job, with stand-ins for Redis, the proxy-service and the browser."""

import asyncio
import json
from dataclasses import replace
from datetime import UTC, datetime, timedelta

import pytest
from redis.exceptions import ConnectionError as RedisConnectionError

from serp_worker import main
from serp_worker.config import CONFIG
from serp_worker.fetch.browser import Page
from serp_worker.fetch.cookie_jar import JarStore
from serp_worker.main import Worker
from serp_worker.models import Job, Result
from serp_worker.proxy_client import Lease


class FakeRedis:
    """Just enough Redis for the worker. While `down` is set every command fails."""

    def __init__(self):
        self.down = False
        self.jobs, self.lists, self.values, self.heartbeats = [], {}, {}, 0

    def check(self):
        if self.down:
            raise RedisConnectionError("Connection closed by server.")

    async def blpop(self, key, timeout):
        self.check()
        await asyncio.sleep(0.01)
        return (key, self.jobs.pop(0)) if self.jobs else None

    async def hset(self, key, mapping):
        self.check()
        self.heartbeats += 1

    async def expire(self, key, ttl):
        self.check()

    async def delete(self, key):
        self.check()

    async def get(self, key):
        self.check()
        return self.values.get(key)

    async def set(self, key, value, ex):
        self.check()
        self.values[key] = value

    async def aclose(self):
        pass

    def pipeline(self, transaction):
        return FakePipeline(self)


class FakePipeline:
    def __init__(self, redis):
        self.redis = redis

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        pass

    def lpush(self, key, value):
        self.item = key, value
        return self

    def expire(self, key, ttl):
        return self

    async def execute(self):
        self.redis.check()
        self.redis.lists[self.item[0]] = json.loads(self.item[1])


class FakeProxy:
    def __init__(self):
        self.reports = []

    async def lease_session(self, country, job_id, attempt, ttl_sec, exclude):
        return Lease(f"l{attempt}", f"s{attempt}", "http://u:p@gateway:1", None)

    async def report_session(self, lease_id, outcome, *rest):
        self.reports.append(outcome)

    async def close(self):
        pass


class HangingBrowser:
    """Every page load runs into its timeout, without really waiting."""

    async def fetch(self, url, proxy_url, cookies, timeout, hl):
        return Page(0, url, "", int(timeout * 1000), 0, TimeoutError("Timeout exceeded")), []

    async def start(self):
        pass

    async def close(self):
        pass


@pytest.fixture
def worker(monkeypatch):
    monkeypatch.setattr(main, "REDIS_RETRY_SEC", 0.02)
    w = Worker(replace(CONFIG, concurrency=2))
    w.redis, w.proxy, w.browser = FakeRedis(), FakeProxy(), HangingBrowser()
    w.jars = JarStore(w.redis, CONFIG.jar_key)
    return w


def job(seconds: float) -> Job:
    return Job(id="j", q="x", deadline_at=datetime.now(UTC) + timedelta(seconds=seconds))


async def until(condition):
    async with asyncio.timeout(3):
        while not condition():
            await asyncio.sleep(0.01)


def test_worker_takes_jobs_again_after_a_redis_restart(worker):
    async def finish(job):
        return Result(id=job.id, status="success")

    worker.handle = finish

    async def scenario():
        running = asyncio.create_task(worker.run())
        await until(lambda: worker.redis.heartbeats)
        worker.redis.down = True
        await asyncio.sleep(0.1)  # every loop meets the outage
        worker.redis.down = False
        worker.redis.jobs += ['{"id": "a", "q": "x"}', '{"id": "b", "q": "x"}']
        await until(lambda: len(worker.redis.lists) == 2)
        worker.stop.set()
        await asyncio.wait_for(running, 3)

    asyncio.run(scenario())
    assert worker.redis.lists["serp:result:a"]["status"] == "success"


def test_heartbeat_survives_a_redis_outage(worker, monkeypatch):
    async def short_pause(seconds):
        await asyncio.sleep(0.01)

    monkeypatch.setattr(worker, "pause", short_pause)

    async def scenario():
        worker.redis.down = True
        beating = asyncio.create_task(worker.heartbeat())
        await asyncio.sleep(0.05)
        worker.redis.down = False
        await until(lambda: worker.redis.heartbeats)
        worker.stop.set()
        await asyncio.wait_for(beating, 3)

    asyncio.run(scenario())


def test_result_is_pushed_once_redis_is_back(worker):
    async def scenario():
        worker.redis.down = True
        pushing = asyncio.create_task(worker.push_result(job(30), Result(id="j", status="success")))
        await asyncio.sleep(0.05)
        worker.redis.down = False
        await asyncio.wait_for(pushing, 3)

    asyncio.run(scenario())
    assert worker.redis.lists["serp:result:j"]["status"] == "success"


def test_result_is_dropped_when_nobody_waits_for_it(worker):
    worker.redis.down = True
    asyncio.run(asyncio.wait_for(worker.push_result(job(-5), Result(id="j", status="success")), 3))
    assert worker.redis.lists == {}


def test_timeout_forced_by_the_client_is_not_blamed_on_the_session(worker):
    result = asyncio.run(worker.handle(job(7)))
    assert set(worker.proxy.reports) == {"unused"}
    assert result.attempts[0].outcome == "timeout"  # the request log still says what happened


def test_full_timeout_is_blamed_on_the_session(worker):
    asyncio.run(worker.handle(job(60)))
    assert set(worker.proxy.reports) == {"timeout"}


class BlockedBrowser(HangingBrowser):
    """Google answers every page load with a captcha."""

    async def fetch(self, url, proxy_url, cookies, timeout, hl):
        return Page(200, "https://www.google.com/sorry/index?q=x", "", 10, 0), []


def test_blocked_search_uses_every_attempt_on_a_new_session(worker):
    worker.browser = BlockedBrowser()
    result = asyncio.run(worker.handle(job(120)))
    assert len({a.session_id for a in result.attempts}) == CONFIG.max_attempts == 20
    assert result.error_code == "upstream_blocked"


def test_blocked_search_that_runs_out_of_time_still_says_blocked(worker):
    class SlowlyBlocked(BlockedBrowser):
        async def fetch(self, *args):
            await asyncio.sleep(0.2)
            return await super().fetch(*args)

    worker.browser = SlowlyBlocked()
    result = asyncio.run(worker.handle(job(CONFIG.min_attempt_time + 0.5)))
    assert 1 <= len(result.attempts) < CONFIG.max_attempts
    assert result.error_code == "upstream_blocked"


def test_cookie_jar(worker):
    cookies = [{"name": "NID", "value": "1", "domain": ".google.com", "path": "/", "secure": True}]

    async def scenario():
        await worker.jars.put("s1", cookies)
        assert await worker.jars.get("s1") == cookies
        worker.redis.values["jar:old"] = '{"NID": "1"}'  # the format before cookies were kept whole
        assert await worker.jars.get("old") == []
        worker.redis.down = True
        await worker.jars.put("s1", cookies)
        assert await worker.jars.get("s1") == []

    asyncio.run(scenario())
