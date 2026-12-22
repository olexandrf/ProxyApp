#!/usr/bin/env bash
# Positive-case checks against a running stack (make up). Needs curl and jq.
set -u
API=${API:-http://localhost:8000}
WEB=${WEB:-http://localhost:3000}
PROXY=${PROXY:-http://localhost:18090}
KEY=${DEMO_API_KEY:-sk_test_demo_key_change_me_000000000000}
pass=0; fail=0
ok()  { echo "  PASS  $1"; pass=$((pass+1)); }
bad() { echo "  FAIL  $1"; fail=$((fail+1)); }
check() { if eval "$2" >/dev/null 2>&1; then ok "$1"; else bad "$1"; fi; }

echo "proxy-service (Go)"
check "healthz"                      "curl -fs $PROXY/healthz"
L=$(curl -s -XPOST $PROXY/v1/leases -d '{"country":"us","worker_id":"check","job_id":"check-1"}')
LID=$(echo "$L" | jq -r .lease_id)
check "lease returns a proxy_url"    "echo '$L' | jq -e '.proxy_url | test(\"-session-.*-lifetime-\")'"
R=$(curl -s -XPOST $PROXY/v1/leases/$LID/report -d '{"outcome":"ok","latency_ms":500}')
check "report ok releases the lease" "echo '$R' | jq -e '.lease == \"released\" and .state == \"idle\"'"
R2=$(curl -s -XPOST $PROXY/v1/leases/$LID/report -d '{"outcome":"ok","latency_ms":500}')
check "repeated report is a duplicate" "echo '$R2' | jq -e '.duplicate == true'"
check "endpoint health"              "curl -fs $PROXY/v1/endpoint/health | jq -e '.status'"

echo "public API (Laravel -> Redis -> worker -> Go -> gateway -> Google)"
Q="coffee grinder $RANDOM"
S=$(curl -s -G "$API/api/search" --data-urlencode "q=$Q" -d country=us -H "X-API-Key: $KEY")
check "search returns organic results" "echo '$S' | jq -e '.search_metadata.status == \"success\" and (.organic_results | length) >= 1'"
check "result has title, link, snippet" "echo '$S' | jq -e '.organic_results[0] | .title and .link and .snippet'"
check "extras: ads, PAA, related"     "echo '$S' | jq -e '(.ads|length)>0 and (.related_questions|length)>0 and (.related_searches|length)>0'"
ID=$(echo "$S" | jq -r .search_metadata.id)
C=$(curl -s -G "$API/api/search" --data-urlencode "q=$Q" -d country=us -H "X-API-Key: $KEY")
check "same query is served from cache" "echo '$C' | jq -e '.search_metadata.cached == true'"
check "GET /api/searches/{id}"        "curl -fs $API/api/searches/$ID -H 'X-API-Key: $KEY' | jq -e '.search_metadata.id'"
E=$(curl -s -G "$API/api/search" --data-urlencode "q=nothingfound $RANDOM" -H "Authorization: Bearer $KEY")
check "no results -> 200 empty"       "echo '$E' | jq -e '.search_metadata.status == \"empty\"'"
check "missing key -> 401"            "[ \$(curl -s -o /dev/null -w '%{http_code}' '$API/api/search?q=x') = 401 ]"

echo "dashboard (Next.js -> Laravel)"
JAR=$(mktemp)
check "login"                         "curl -fs -c $JAR -XPOST $WEB/api/session -H 'Content-Type: application/json' -d '{\"email\":\"demo@example.com\",\"password\":\"password\"}'"
check "stats"                         "curl -fs -b $JAR $WEB/api/backend/stats | jq -e '.total >= 1'"
check "recent searches"               "curl -fs -b $JAR '$WEB/api/backend/requests?limit=5' | jq -e 'length >= 1'"
check "proxy sessions via Laravel"    "curl -fs -b $JAR $WEB/api/backend/proxy/sessions | jq -e '.total >= 1'"
check "workers online"                "curl -fs -b $JAR $WEB/api/backend/workers | jq -e '(.workers|length) >= 1'"
check "gateway health via Laravel"   "curl -fs -b $JAR $WEB/api/backend/proxy/health | jq -e '.status'"
check "overview page renders"         "curl -fs -b $JAR $WEB/ | grep -q 'SERP API'"
rm -f "$JAR"

echo; echo "passed: $pass, failed: $fail"
[ "$fail" -eq 0 ]
