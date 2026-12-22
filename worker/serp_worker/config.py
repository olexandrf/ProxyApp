"""Worker settings from environment variables."""

import os
import socket
from dataclasses import dataclass


@dataclass(frozen=True)
class Config:
    redis_url: str = os.getenv("REDIS_URL", "redis://redis:6379/0")
    proxy_service_url: str = os.getenv("PROXY_SERVICE_URL", "http://proxy:8090")
    google_base_url: str = os.getenv("GOOGLE_BASE_URL", "https://www.google.com").rstrip("/")
    worker_id: str = os.getenv("WORKER_ID") or socket.gethostname()
    concurrency: int = int(os.getenv("WORKER_CONCURRENCY", "4"))
    max_attempts: int = int(os.getenv("MAX_ATTEMPTS", "3"))
    attempt_timeout: float = float(os.getenv("ATTEMPT_TIMEOUT", "20"))  # one page load in Chromium
    min_attempt_time: float = float(os.getenv("MIN_ATTEMPT_TIME", "3"))
    result_ttl: int = int(os.getenv("RESULT_TTL", "120"))
    raw_ttl: int = int(os.getenv("RAW_HTML_TTL", "86400"))
    parser_version: str = "2026.12.2"

    jobs_key: str = "serp:jobs:stream"
    jobs_group: str = "workers"
    result_key: str = "serp:result:{id}"
    raw_key: str = "serp:raw:{id}"
    jar_key: str = "jar:{session}"
    heartbeat_key: str = "serp:workers:{id}"


CONFIG = Config()
