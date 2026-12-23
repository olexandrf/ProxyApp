#!/usr/bin/env bash
# Checks everything `make up` needs, before anything is built or started.
# Run: ./scripts/preflight.sh  (or make preflight; make up and make prod run it first)
# SKIP_PROXY_CHECK=1 skips the one test request through the proxy gateway.
set -u
cd "$(dirname "$0")/.."

PROJECT=serp-api                 # `name:` in docker-compose.yml
GATEWAY=rp.scrapegw.com:6060     # PROXY_GATEWAY in docker-compose.yml
errors=0; warnings=0
ok()   { echo "  ok    $1"; }
warn() { echo "  WARN  $1"; warnings=$((warnings+1)); }
fail() { echo "  FAIL  $1"; errors=$((errors+1)); }
have() { command -v "$1" >/dev/null 2>&1; }

# The value compose will use: the shell environment first, then .env.
env_get() {
  local v
  eval "v=\${$1-}"
  if [ -z "$v" ] && [ -f .env ]; then
    v=$(grep -E "^$1=" .env | tail -1 | cut -d= -f2-)
    v=${v%\"}; v=${v#\"}; v=${v%\'}; v=${v#\'}
  fi
  echo "${v:-${2-}}"
}

echo "Docker"
if ! have docker; then
  fail "docker is not installed: https://docs.docker.com/get-docker/"
elif ! docker info >/dev/null 2>&1; then
  if docker info 2>&1 | grep -qi 'permission denied'; then
    fail "no permission to use Docker: add your user to the docker group, or use sudo"
  else
    fail "the Docker daemon is not running: start Docker Desktop (or: sudo systemctl start docker)"
  fi
elif ! docker compose version >/dev/null 2>&1; then
  fail "Docker Compose v2 is missing (the 'docker compose' command): update Docker"
else
  ok "Docker $(docker version --format '{{.Server.Version}}' 2>/dev/null), Compose $(docker compose version --short)"
  mem=$(docker info --format '{{.MemTotal}}' 2>/dev/null || echo 0)
  mem_gb=$((mem / 1024 / 1024 / 1024))
  if [ "$mem" -lt $((3500 * 1024 * 1024)) ]; then
    warn "Docker has ${mem_gb} GB of memory; give it at least 4 GB (Docker Desktop → Settings → Resources). Chromium in the worker needs it"
  else
    ok "Docker memory: about ${mem_gb} GB"
  fi
fi

free_kb=$(df -Pk . | awk 'NR==2 {print $4}')
if [ "${free_kb:-0}" -lt $((10 * 1024 * 1024)) ]; then
  warn "less than 10 GB of free disk; the images (Chromium, PHP, Node, Go) take about 5 GB"
else
  ok "free disk: $((free_kb / 1024 / 1024)) GB"
fi

echo "Configuration (.env)"
if [ ! -f .env ]; then
  cp .env.example .env
  fail "there was no .env, so it was created from .env.example: fill in PROXY_USER and PROXY_PASS, then run this again"
else
  ok ".env exists"
fi
user=$(env_get PROXY_USER); pass=$(env_get PROXY_PASS)
if [ -z "$user" ] || [ -z "$pass" ]; then
  fail "PROXY_USER and PROXY_PASS must be set in .env (the ProxyScrape credentials)"
else
  ok "PROXY_USER and PROXY_PASS are set"
fi

echo "Ports"
# Ports already published by this project's running containers are fine: compose recreates them.
ours=$(docker ps --filter "label=com.docker.compose.project=$PROJECT" --format '{{.Ports}}' 2>/dev/null)
check_port() {  # name, port, variable that changes it
  if case "$ours" in *":$2->"*) true ;; *) false ;; esac; then
    ok "$2 ($1) is used by this stack, which is already running"
  elif (exec 3<>"/dev/tcp/127.0.0.1/$2") 2>/dev/null; then
    if [ -n "$3" ]; then
      fail "port $2 ($1) is in use by another program: stop it, or set $3 in .env"
    else
      fail "port $2 ($1) is in use by another program: stop it (for example, a local Postgres)"
    fi
  else
    ok "$2 ($1) is free"
  fi
}
check_port dashboard "$(env_get WEB_HOST_PORT 3000)" WEB_HOST_PORT
check_port api "$(env_get API_HOST_PORT 8000)" API_HOST_PORT
check_port proxy-service "$(env_get PROXY_HOST_PORT 18090)" PROXY_HOST_PORT
check_port postgres 5432 ""

echo "Proxy gateway"
if [ "${SKIP_PROXY_CHECK:-0}" = 1 ]; then
  ok "skipped (SKIP_PROXY_CHECK=1)"
elif [ -z "$user" ] || [ -z "$pass" ]; then
  warn "skipped: no credentials"
elif ! have curl; then
  warn "skipped: curl is not installed"
else
  # One small plain-HTTP request, the same one the proxy-service health check makes.
  # The credentials go to curl on stdin, so they do not show up in the process list.
  esc() { printf '%s' "$1" | sed 's/[\\"]/\\&/g'; }
  code=$(printf 'proxy-user = "%s:%s"\n' "$(esc "$user-country-us")" "$(esc "$pass")" |
    curl -s -o /dev/null -w '%{http_code}' -m 20 -x "http://$GATEWAY" -K - http://ipinfo.io/json)
  case "$code" in
    200) ok "a test request through $GATEWAY worked" ;;
    407) fail "the gateway rejected PROXY_USER / PROXY_PASS (HTTP 407): check them in .env" ;;
    000) warn "could not reach $GATEWAY in 20 s: check the network. The stack will start, but searches will fail" ;;
    *)   warn "a test request through $GATEWAY returned HTTP $code" ;;
  esac
fi

echo "Optional tools"
for t in curl jq; do
  if have "$t"; then ok "$t (used by make check)"; else warn "$t is not installed; make check needs it"; fi
done
if have go; then ok "$(go env GOVERSION) (used by make test)"; else warn "go is not installed; make test needs Go 1.23+ for the proxy-service tests"; fi

echo
if [ "$errors" -gt 0 ]; then
  echo "Preflight: $errors problem(s) to fix, $warnings warning(s)."
  exit 1
fi
echo "Preflight: ready ($warnings warning(s))."
