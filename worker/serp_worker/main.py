"""Worker loop: take a job from the stream -> lease a proxy session -> fetch in Chromium -> classify -> report ->
parse -> LPUSH the result and confirm the job. Several jobs run concurrently (WORKER_CONCURRENCY).

Flow and contracts: docs/worker/README.md, docs/FLOW.md.
"""

import asyncio
import contextlib
import json
import logging
import signal
import time
from datetime import UTC, datetime
from urllib.parse import urlencode

import redis.asyncio as aioredis
from redis.exceptions import RedisError

from .classify import classify, classify_exception, failure_code, sorry_ip
from .config import CONFIG, Config
from .fetch.browser import BrowserFetcher
from .fetch.cookie_jar import JarStore
from .job_queue import MAX_DELIVERIES, RENEW_SEC, Entry, JobQueue
from .models import Attempt, Job, Outcome, Result
from .parse import is_empty_serp, parse_serp
from .proxy_client import ProxyClient, ProxyUnavailable

log = logging.getLogger("worker")

# Reported to the Go service when the client's own deadline cut a page load short: that says
# nothing about the session or the gateway, so neither may be blamed for it.
UNUSED = "unused"

REDIS_RETRY_SEC = 1.0

# Laravel waits this long past the deadline (SearchService::AWAIT_GRACE_SEC).
RESULT_GRACE_SEC = 2.0


def empty_parsed() -> dict:
    return {"organic_results": [], "ads": [], "related_questions": [], "related_searches": []}


RETRYABLE = {
    Outcome.CAPTCHA,
    Outcome.JS_CHALLENGE,
    Outcome.CONSENT,
    Outcome.PROXY_ERROR,
    Outcome.TIMEOUT,
    Outcome.GEO_MISMATCH,
    Outcome.GOOGLE_5XX,
}


def search_url(cfg: Config, job: Job) -> str:
    params = {"q": job.q, "gl": job.gl, "hl": job.hl, "pws": "0"}
    if job.page > 1:
        params["start"] = str((job.page - 1) * 10)
    return f"{cfg.google_base_url}/search?{urlencode(params)}"


class Worker:
    def __init__(self, cfg: Config):
        self.cfg = cfg
        # socket_timeout must stay above job_queue.BLOCK_MS; it frees a loop stuck on a dead connection.
        self.redis = aioredis.from_url(
            cfg.redis_url, decode_responses=True, socket_timeout=10, socket_connect_timeout=5
        )
        self.proxy = ProxyClient(cfg.proxy_service_url, cfg.worker_id)
        self.jars = JarStore(self.redis, cfg.jar_key)
        self.queue = JobQueue(self.redis, cfg.jobs_key, cfg.jobs_group, cfg.worker_id)
        self.browser = BrowserFetcher()
        self.stop = asyncio.Event()
        self.busy = 0
        self.done = 0
        self.failed = 0
        self.started_at = datetime.now(UTC).isoformat()

    # ------------------------------------------------------------------ one job

    async def handle(self, job: Job) -> Result:
        t0 = time.monotonic()
        res = Result(id=job.id, status="failed", parser_version=self.cfg.parser_version, worker_id=self.cfg.worker_id)
        log.info(
            "job %s started: q=%r gl=%s hl=%s page=%d, %.1fs left",
            job.id,
            job.q,
            job.gl,
            job.hl,
            job.page,
            job.seconds_left(),
        )
        if job.seconds_left() < self.cfg.min_attempt_time:
            log.warning("job %s expired before the first attempt", job.id)
            res.status, res.error_code = "expired", "timeout"
            return res

        url = search_url(self.cfg, job)
        log.info("job %s fetching %s", job.id, url)
        exclude: list[str] = []
        last_error = "upstream_blocked"
        while len(res.attempts) < self.cfg.max_attempts:
            left = job.seconds_left()
            if left < self.cfg.min_attempt_time:
                last_error = "timeout"
                break
            n = len(res.attempts) + 1
            try:
                ttl_sec = int(self.cfg.attempt_timeout + 10)
                lease = await self.proxy.lease_session(job.gl, job.id, n, ttl_sec, exclude)
            except ProxyUnavailable as e:
                if e.retry_after and left - e.retry_after > self.cfg.min_attempt_time:
                    log.info("job %s waiting %.1fs for a free session (%s)", job.id, e.retry_after, e.code)
                    await asyncio.sleep(e.retry_after)
                    continue
                log.warning("job %s gives up on the proxy: %s", job.id, e.code)
                last_error = "proxy_unavailable"
                break

            cookies = await self.jars.get(lease.session_id)
            page_timeout = min(self.cfg.attempt_timeout, job.seconds_left())
            page, jar = await self.browser.fetch(url, lease.proxy_url, cookies, page_timeout, job.hl)
            mode = "browser"
            outcome = classify_exception(page.error) if page.error else classify(page.status, page.url, page.body)

            parsed = None
            if outcome == Outcome.OK:
                parsed = parse_serp(page.body)
                if not parsed["organic_results"]:
                    outcome = Outcome.EMPTY if is_empty_serp(page.body) else Outcome.PARSE_FAILED
            if outcome in (Outcome.OK, Outcome.EMPTY):
                await self.jars.put(lease.session_id, jar)

            detail = str(page.error)[:200] if page.error else ("" if outcome == Outcome.OK else page.url)
            observed = sorry_ip(page.body) if outcome == Outcome.CAPTCHA else None
            cut_short = outcome == Outcome.TIMEOUT and page_timeout < self.cfg.attempt_timeout
            reported = UNUSED if cut_short else outcome.value
            await self.proxy.report_session(
                lease.lease_id, reported, page.latency_ms, page.status or None, mode, page.bytes, detail, observed
            )
            res.attempts.append(
                Attempt(
                    n=n,
                    session_id=lease.session_id,
                    exit_ip=observed or lease.exit_ip,
                    mode=mode,
                    outcome=outcome.value,
                    http_status=page.status or None,
                    latency_ms=page.latency_ms,
                    bytes=page.bytes,
                    detail=detail,
                )
            )
            log.info(
                "job %s attempt %d session %s mode %s -> %s (%d ms)",
                job.id,
                n,
                lease.session_id,
                mode,
                outcome.value,
                page.latency_ms,
            )

            if outcome in (Outcome.OK, Outcome.EMPTY):
                res.status = "success" if outcome == Outcome.OK else "empty"
                res.error_code = None
                res.parsed = parsed or empty_parsed()
                res.fetch_mode, res.final_session_id = mode, lease.session_id
                break
            if outcome == Outcome.PARSE_FAILED:
                last_error = "parse_error"
                await self.redis.set(self.cfg.raw_key.format(id=job.id), page.body, ex=self.cfg.raw_ttl)
                res.has_raw_html = True
                break
            if outcome == Outcome.PROXY_AUTH:
                last_error = "proxy_unavailable"
                break
            exclude.append(lease.session_id)
            last_error = (
                "timeout"
                if outcome == Outcome.TIMEOUT and job.seconds_left() < self.cfg.min_attempt_time
                else failure_code([a.outcome for a in res.attempts])
            )

        if res.status == "failed":
            res.error_code = last_error
        res.total_time_ms = int((time.monotonic() - t0) * 1000)
        log.info(
            "job %s finished: status=%s error=%s attempts=%d results=%d in %d ms",
            job.id,
            res.status,
            res.error_code,
            len(res.attempts),
            len((res.parsed or {}).get("organic_results", [])),
            res.total_time_ms,
        )
        return res

    # ------------------------------------------------------------------ loops

    async def pause(self, seconds: float) -> None:
        """Sleeps, but wakes up at once when the worker is told to stop."""
        with contextlib.suppress(TimeoutError):
            await asyncio.wait_for(self.stop.wait(), timeout=seconds)

    async def push_result(self, job: Job, res: Result, entry_id: str) -> None:
        """Hands the result to Laravel and confirms the job in one transaction, retrying through
        a Redis restart while Laravel still waits."""
        key = self.cfg.result_key.format(id=job.id)
        payload = json.dumps(res.to_dict())
        while True:
            try:
                async with self.redis.pipeline(transaction=True) as pipe:
                    pipe.lpush(key, payload)
                    pipe.expire(key, self.cfg.result_ttl)
                    self.queue.confirm(pipe, entry_id)
                    await pipe.execute()
                log.info("job %s result pushed to %s", job.id, key)
                return
            except (RedisError, OSError) as e:
                if job.seconds_left() + RESULT_GRACE_SEC <= 0:
                    log.error("job %s result lost, Redis is unavailable: %s", job.id, e)
                    return
                log.warning("job %s result not pushed, retrying: %s", job.id, e)
                await asyncio.sleep(REDIS_RETRY_SEC)

    async def consume(self, slot: int):
        while not self.stop.is_set():
            try:
                entry = await self.queue.take()
            except (RedisError, OSError) as e:
                # A Redis restart must not end the loop: the process would live on and take no jobs.
                log.warning("slot %d: Redis is unavailable, retrying: %s", slot, e)
                await self.pause(REDIS_RETRY_SEC)
                continue
            if not entry:
                continue
            try:
                await self.process(entry)
            finally:
                self.queue.release(entry.id)

    async def process(self, entry: Entry) -> None:
        try:
            job = Job.from_dict(json.loads(entry.payload))
        except Exception:
            log.exception("bad job payload: %r", entry.payload[:200])
            await self.discard(entry.id)
            return
        if entry.deliveries > 1:
            log.warning("job %s taken over from a worker that stopped, delivery %d", job.id, entry.deliveries)
        self.busy += 1
        try:
            if entry.deliveries > MAX_DELIVERIES:
                log.error("job %s given up after %d deliveries", job.id, MAX_DELIVERIES)
                res = self.internal_error(job)
            else:
                res = await self.handle(job)
        except Exception:
            log.exception("job %s crashed", job.id)
            res = self.internal_error(job)
        finally:
            self.busy -= 1
        if res.status in ("success", "empty"):
            self.done += 1
        else:
            self.failed += 1
        await self.push_result(job, res, entry.id)

    def internal_error(self, job: Job) -> Result:
        return Result(id=job.id, status="failed", error_code="internal_error", worker_id=self.cfg.worker_id)

    async def discard(self, entry_id: str) -> None:
        """Drops an unreadable entry; if Redis is away, it is taken again and dropped then."""
        with contextlib.suppress(RedisError, OSError):
            async with self.redis.pipeline(transaction=True) as pipe:
                self.queue.confirm(pipe, entry_id)
                await pipe.execute()

    async def renew_claims(self) -> None:
        """Runs until cancelled, not until `stop`: the last jobs still finish after it."""
        while True:
            await asyncio.sleep(RENEW_SEC)
            try:
                await self.queue.renew()
            except (RedisError, OSError) as e:
                log.warning("claims not renewed: %s", e)

    async def heartbeat(self):
        key = self.cfg.heartbeat_key.format(id=self.cfg.worker_id)
        while not self.stop.is_set():
            try:
                await self.redis.hset(
                    key,
                    mapping={
                        "id": self.cfg.worker_id,
                        "started_at": self.started_at,
                        "concurrency": self.cfg.concurrency,
                        "busy": self.busy,
                        "jobs_done": self.done,
                        "jobs_failed": self.failed,
                        "browser": 1,
                        "seen_at": datetime.now(UTC).isoformat(),
                    },
                )
                await self.redis.expire(key, 15)
            except (RedisError, OSError) as e:
                log.warning("heartbeat not sent: %s", e)
            await self.pause(5)

    async def run(self):
        log.info(
            "worker %s: concurrency=%d attempt_timeout=%.0fs google=%s",
            self.cfg.worker_id,
            self.cfg.concurrency,
            self.cfg.attempt_timeout,
            self.cfg.google_base_url,
        )
        await self.browser.start()  # one Chromium for all jobs; fail fast if it cannot start
        tasks = [asyncio.create_task(self.consume(i)) for i in range(self.cfg.concurrency)]
        tasks.append(asyncio.create_task(self.heartbeat()))
        renewing = asyncio.create_task(self.renew_claims())
        await self.stop.wait()
        await asyncio.gather(*tasks, return_exceptions=True)
        renewing.cancel()
        with contextlib.suppress(RedisError, OSError):
            await self.queue.leave()
        with contextlib.suppress(RedisError, OSError):
            await self.redis.delete(self.cfg.heartbeat_key.format(id=self.cfg.worker_id))
        await self.browser.close()
        await self.proxy.close()
        await self.redis.aclose()


async def main():
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s %(message)s")
    w = Worker(CONFIG)
    loop = asyncio.get_running_loop()
    for sig in (signal.SIGINT, signal.SIGTERM):
        loop.add_signal_handler(sig, w.stop.set)
    await w.run()


if __name__ == "__main__":
    asyncio.run(main())
