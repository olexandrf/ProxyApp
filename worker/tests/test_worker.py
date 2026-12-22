"""The worker loops and one job, with stand-ins for Redis, the proxy-service and the browser."""

import asyncio
import json
import time
from dataclasses import replace
from datetime import UTC, datetime, timedelta

import pytest
from redis.exceptions import ConnectionError as RedisConnectionError
from redis.exceptions import ResponseError

from serp_worker import job_queue, main
from serp_worker.config import CONFIG
from serp_worker.fetch.browser import Page
from serp_worker.fetch.cookie_jar import JarStore
from serp_worker.job_queue import MAX_DELIVERIES, JobQueue
from serp_worker.main import Worker
from serp_worker.models import Job, Result
from serp_worker.proxy_client import Lease


class FakeRedis:
    """Just enough Redis for the worker. While `down` is set every command fails."""

    def __init__(self):
        self.down = False
        self.lists, self.values, self.heartbeats = {}, {}, 0
        self.restart()

    def restart(self):
        """Redis came back empty: no stream, no group."""
        self.stream, self.pending, self.group, self.last_id = {}, {}, False, 0

    def add_job(self, payload: str) -> str:
        self.last_id += 1
        self.stream[f"{self.last_id}-0"] = {"job": payload}
        return f"{self.last_id}-0"

    def check(self):
        if self.down:
            raise RedisConnectionError("Connection closed by server.")

    def check_group(self):
        self.check()
        if not self.group:
            raise ResponseError("NOGROUP No such key or consumer group")

    async def xgroup_create(self, key, group, id, mkstream):
        self.check()
        assert id == "0"
        self.group = True

    async def xgroup_delconsumer(self, key, group, consumer):
        self.check_group()

    async def xreadgroup(self, group, consumer, streams, count, block):
        self.check_group()
        await asyncio.sleep(0.01)
        for entry_id, fields in self.stream.items():
            if entry_id not in self.pending:
                self.pending[entry_id] = {"consumer": consumer, "at": time.monotonic(), "count": 1}
                return [[next(iter(streams)), [(entry_id, fields)]]]
        return []

    async def xpending_range(self, key, group, min, max, count, idle=0, consumername=None):
        self.check_group()
        return [
            {"message_id": i, "consumer": p["consumer"], "times_delivered": p["count"]}
            for i, p in self.pending.items()
            if (time.monotonic() - p["at"]) * 1000 >= idle and consumername in (None, p["consumer"])
        ][:count]

    async def xclaim(self, key, group, consumer, min_idle, ids, justid=False):
        self.check_group()
        claimed = []
        for i in ids:
            p = self.pending.get(i)
            if p and (time.monotonic() - p["at"]) * 1000 >= min_idle:
                p.update(consumer=consumer, at=time.monotonic(), count=p["count"] + (not justid))
                claimed.append(i if justid else (i, self.stream[i]))
        return claimed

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
        self.redis, self.item, self.done = redis, None, []

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        pass

    def lpush(self, key, value):
        self.item = key, value
        return self

    def expire(self, key, ttl):
        return self

    def xack(self, key, group, entry_id):
        self.done.append((self.redis.pending, entry_id))

    def xdel(self, key, entry_id):
        self.done.append((self.redis.stream, entry_id))

    async def execute(self):
        self.redis.check()
        if self.item:
            self.redis.lists[self.item[0]] = json.loads(self.item[1])
        for entries, entry_id in self.done:
            entries.pop(entry_id, None)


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
    monkeypatch.setattr(main, "RENEW_SEC", 0.02)
    monkeypatch.setattr(job_queue, "CLAIM_IDLE_MS", 150)
    w = Worker(replace(CONFIG, concurrency=2))
    w.redis, w.proxy, w.browser = FakeRedis(), FakeProxy(), HangingBrowser()
    w.jars = JarStore(w.redis, CONFIG.jar_key)
    w.queue = queue(w.redis, "w1")
    return w


def queue(redis, consumer: str) -> JobQueue:
    return JobQueue(redis, CONFIG.jobs_key, CONFIG.jobs_group, consumer)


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
        worker.redis.restart()
        worker.redis.add_job('{"id": "a", "q": "x"}')
        worker.redis.add_job('{"id": "b", "q": "x"}')
        await until(lambda: len(worker.redis.lists) == 2)
        worker.stop.set()
        await asyncio.wait_for(running, 3)

    asyncio.run(scenario())
    assert worker.redis.lists["serp:result:a"]["status"] == "success"
    assert not worker.redis.stream and not worker.redis.pending  # confirmed and deleted


def test_job_of_a_dead_worker_is_taken_over(worker):
    async def finish(job):
        return Result(id=job.id, status="success")

    worker.handle = finish

    async def scenario():
        await worker.queue.take()  # creates the group
        worker.redis.add_job('{"id": "a", "q": "x"}')
        dead = await queue(worker.redis, "dead").take()  # taken, never confirmed
        assert dead.deliveries == 1
        assert await worker.queue.take() is None  # too early: it could still be running
        running = asyncio.create_task(worker.run())
        await until(lambda: "serp:result:a" in worker.redis.lists)
        worker.stop.set()
        await asyncio.wait_for(running, 3)

    asyncio.run(scenario())
    assert not worker.redis.stream and not worker.redis.pending


def test_slow_job_is_not_given_to_a_second_worker(worker):
    started = []

    async def slow(job):
        started.append(job.id)
        await asyncio.sleep(0.5)  # more than three times CLAIM_IDLE_MS
        return Result(id=job.id, status="success")

    worker.handle = slow

    async def scenario():
        other = queue(worker.redis, "w2")
        worker.redis.add_job('{"id": "a", "q": "x"}')
        running = asyncio.create_task(worker.run())
        await until(lambda: started)
        worker.stop.set()  # the claim is renewed while a stopping worker finishes, too
        while not running.done():
            assert await other.take() is None
        await running

    asyncio.run(scenario())
    assert started == ["a"]
    assert worker.redis.lists["serp:result:a"]["status"] == "success"


def test_job_that_keeps_killing_workers_is_given_up(worker):
    async def scenario():
        await worker.queue.take()
        entry_id = worker.redis.add_job('{"id": "a", "q": "x"}')
        await worker.redis.xreadgroup("workers", "dead", {CONFIG.jobs_key: ">"}, 1, 0)
        worker.redis.pending[entry_id].update(count=MAX_DELIVERIES, at=0)
        await worker.process(await worker.queue.take())

    asyncio.run(scenario())
    assert worker.redis.lists["serp:result:a"]["error_code"] == "internal_error"
    assert worker.proxy.reports == []  # no attempt was made
    assert not worker.redis.stream


def test_unreadable_job_is_dropped(worker):
    async def scenario():
        await worker.queue.take()
        worker.redis.add_job("not json")
        await worker.process(await worker.queue.take())

    asyncio.run(scenario())
    assert not worker.redis.stream and not worker.redis.pending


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
        pushing = asyncio.create_task(worker.push_result(job(30), Result(id="j", status="success"), "1-0"))
        await asyncio.sleep(0.05)
        worker.redis.down = False
        await asyncio.wait_for(pushing, 3)

    asyncio.run(scenario())
    assert worker.redis.lists["serp:result:j"]["status"] == "success"


def test_result_is_dropped_when_nobody_waits_for_it(worker):
    worker.redis.down = True
    asyncio.run(asyncio.wait_for(worker.push_result(job(-5), Result(id="j", status="success"), "1-0"), 3))
    assert worker.redis.lists == {}


def test_timeout_forced_by_the_client_is_not_blamed_on_the_session(worker):
    result = asyncio.run(worker.handle(job(7)))
    assert set(worker.proxy.reports) == {"unused"}
    assert result.attempts[0].outcome == "timeout"  # the request log still says what happened


def test_full_timeout_is_blamed_on_the_session(worker):
    asyncio.run(worker.handle(job(60)))
    assert set(worker.proxy.reports) == {"timeout"}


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
