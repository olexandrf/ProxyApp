#!/bin/sh
# Dev start: the code is bind-mounted to /app. Dependencies go into /app/.venv,
# so they show up on the host for the IDE. Playwright is pinned to the version
# baked into the image, because the Chromium in /ms-playwright belongs to it.
set -e
PW=$(python -c 'import importlib.metadata as m; print(m.version("playwright"))')
[ -x .venv/bin/python ] || python -m venv .venv
.venv/bin/pip install -q --disable-pip-version-check \
  -r requirements.txt -r requirements-dev.txt "playwright==$PW"
exec .venv/bin/python -m serp_worker.main "$@"
