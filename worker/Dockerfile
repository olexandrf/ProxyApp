FROM python:3.12-slim AS base

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1 \
    PLAYWRIGHT_BROWSERS_PATH=/ms-playwright

WORKDIR /app

# Install runtime dependencies & Chromium once
COPY requirements.txt ./
RUN apt-get update \
    && apt-get install -y --no-install-recommends libatomic1 \
    && rm -rf /var/lib/apt/lists/*
RUN --mount=type=cache,target=/root/.cache/pip \
    pip install -r requirements.txt \
    && pip install playwright \
    && playwright install --with-deps chromium \
    && rm -rf /var/lib/apt/lists/*

FROM base AS dev
COPY requirements-dev.txt ./
RUN --mount=type=cache,target=/root/.cache/pip \
    pip install -r requirements-dev.txt
COPY serp_worker ./serp_worker
COPY tests ./tests
CMD ["pytest"]

# Development: the code is bind-mounted to /app (docker-compose.override.yml),
# dependencies are installed into /app/.venv so the host IDE can index them.
# Built on `dev`, so `docker compose run worker pytest` also works.
FROM dev AS local
CMD ["sh", "docker/dev.sh"]

FROM base AS runtime
RUN useradd --create-home --shell /usr/sbin/nologin appuser \
    && chown -R appuser:appuser /ms-playwright

COPY --chown=appuser:appuser serp_worker ./serp_worker

USER appuser
CMD ["python", "-m", "serp_worker.main"]