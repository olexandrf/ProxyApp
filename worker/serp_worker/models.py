"""Job, attempt and result shapes (contracts: docs/worker/README.md)."""

from dataclasses import asdict, dataclass, field
from datetime import UTC, datetime
from enum import Enum
from typing import Any


class Outcome(str, Enum):
    OK = "ok"
    EMPTY = "empty"
    CAPTCHA = "captcha"
    JS_CHALLENGE = "js_challenge"
    CONSENT = "consent"
    PROXY_ERROR = "proxy_error"
    PROXY_AUTH = "proxy_auth"
    TIMEOUT = "timeout"
    GEO_MISMATCH = "geo_mismatch"
    GOOGLE_5XX = "google_5xx"
    PARSE_FAILED = "parse_failed"


@dataclass
class Job:
    id: str
    q: str
    gl: str = "us"
    hl: str = "en"
    page: int = 1
    deadline_at: datetime | None = None
    enqueued_at: datetime | None = None
    # Test job from the dashboard playground: fetch directly, without a proxy session.
    test: bool = False

    @classmethod
    def from_dict(cls, d: dict) -> "Job":
        def ts(v):
            if not v:
                return None
            return datetime.fromisoformat(str(v).replace("Z", "+00:00"))

        return cls(
            id=d["id"],
            q=d["q"],
            gl=(d.get("gl") or "us").lower(),
            hl=d.get("hl") or "en",
            page=int(d.get("page") or 1),
            deadline_at=ts(d.get("deadline_at")),
            enqueued_at=ts(d.get("enqueued_at")),
            test=bool(d.get("test", False)),
        )

    def seconds_left(self) -> float:
        if self.deadline_at is None:
            return 30.0
        return (self.deadline_at - datetime.now(UTC)).total_seconds()


@dataclass
class Attempt:
    n: int
    session_id: str | None
    exit_ip: str | None
    mode: str
    outcome: str
    http_status: int | None
    latency_ms: int
    bytes: int = 0
    detail: str = ""


@dataclass
class Result:
    id: str
    status: str  # success | empty | failed | expired
    error_code: str | None = None  # upstream_blocked | parse_error | proxy_unavailable | timeout
    fetch_mode: str | None = None
    final_session_id: str | None = None
    total_time_ms: int = 0
    attempts: list = field(default_factory=list)
    parsed: dict[str, Any] = field(default_factory=dict)
    has_raw_html: bool = False
    parser_version: str = ""
    worker_id: str = ""

    def to_dict(self) -> dict:
        d = asdict(self)
        d["attempts"] = [asdict(a) if not isinstance(a, dict) else a for a in self.attempts]
        return d
