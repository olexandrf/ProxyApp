"""Client for the Go proxy-service (POST /v1/leases, POST /v1/leases/{id}/report)."""

import logging
from dataclasses import dataclass
from urllib.parse import urlsplit, urlunsplit

import httpx

log = logging.getLogger("worker.proxy")


@dataclass
class Lease:
    lease_id: str
    session_id: str
    proxy_url: str
    exit_ip: str | None


class ProxyUnavailable(Exception):
    def __init__(self, code: str, retry_after: float):
        super().__init__(code)
        self.code = code
        self.retry_after = retry_after


def redact(proxy_url: str) -> str:
    """Hides the proxy password, so a proxy URL can go into the logs."""
    parts = urlsplit(proxy_url)
    if not parts.password:
        return proxy_url
    netloc = f"{parts.username}:xxxxx@{parts.hostname}"
    if parts.port:
        netloc += f":{parts.port}"
    return urlunsplit(parts._replace(netloc=netloc))


class ProxyClient:
    def __init__(self, base_url: str, worker_id: str):
        self.worker_id = worker_id
        self.http = httpx.AsyncClient(base_url=base_url, timeout=5.0)

    async def lease_session(self, country: str, job_id: str, attempt: int, ttl_sec: int, exclude: list[str]) -> Lease:
        """Asks the proxy-service for a sticky session for one attempt of a job."""
        payload = {
            "country": country,
            "worker_id": self.worker_id,
            "job_id": job_id,
            "attempt": attempt,
            "ttl_sec": ttl_sec,
            "exclude_sessions": exclude,
        }
        log.info("job %s attempt %d: POST /v1/leases %s", job_id, attempt, payload)
        try:
            r = await self.http.post("/v1/leases", json=payload)
        except httpx.HTTPError as e:
            log.warning("job %s attempt %d: proxy-service unreachable: %s", job_id, attempt, e)
            raise ProxyUnavailable("proxy_service_unreachable", 2.0) from e

        if r.status_code == 503:
            body = r.json()
            code = body.get("error", "unavailable")
            retry_after = body.get("retry_after_ms", 2000) / 1000
            log.warning("job %s attempt %d: lease refused (%s), retry after %.1fs", job_id, attempt, code, retry_after)
            raise ProxyUnavailable(code, retry_after)
        if r.status_code != 200:
            log.warning(
                "job %s attempt %d: lease failed with HTTP %d: %s", job_id, attempt, r.status_code, r.text[:200]
            )
            raise ProxyUnavailable(f"lease_http_{r.status_code}", 0)

        d = r.json()
        lease = Lease(d["lease_id"], d["session_id"], d["proxy_url"], d.get("exit_ip"))
        log.info(
            "job %s attempt %d: leased %s session %s proxy %s exit_ip %s fresh %s",
            job_id,
            attempt,
            lease.lease_id,
            lease.session_id,
            redact(lease.proxy_url),
            lease.exit_ip,
            d.get("fresh"),
        )
        return lease

    async def report_session(
        self,
        lease_id: str,
        outcome: str,
        latency_ms: int,
        http_status: int | None,
        mode: str,
        bytes_: int,
        detail: str = "",
        observed_ip: str | None = None,
    ) -> None:
        """Tells the proxy-service how the attempt went and releases the lease.

        Best effort: if the Go service is down the lease expires on its own (TTL).
        """
        payload = {
            "outcome": outcome,
            "latency_ms": latency_ms,
            "http_status": http_status,
            "mode": mode,
            "bytes": bytes_,
            "detail": detail[:200],
        }
        if observed_ip:
            payload["observed_ip"] = observed_ip
        log.info("lease %s: POST /v1/leases/%s/report %s", lease_id, lease_id, payload)
        try:
            r = await self.http.post(f"/v1/leases/{lease_id}/report", json=payload, timeout=1.0)
        except httpx.HTTPError as e:
            log.warning("lease %s: report not delivered, the lease will expire on its own: %s", lease_id, e)
            return
        if r.status_code != 200:
            log.warning("lease %s: report failed with HTTP %d: %s", lease_id, r.status_code, r.text[:200])
            return
        d = r.json()
        log.info(
            "lease %s: session %s is now %s (reason %s, strikes %s), lease %s",
            lease_id,
            d.get("session_id"),
            d.get("state"),
            d.get("reason"),
            d.get("strikes"),
            d.get("lease"),
        )

    async def close(self):
        await self.http.aclose()
