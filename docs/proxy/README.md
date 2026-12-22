# Proxy service (Go)

**Responsible for:** issuing sticky residential-proxy sessions to workers, rotation, cooldown of blocked sessions, the burned-IP map, gateway health, and dashboard data. It does not carry traffic itself.

## Stack
Go 1.23, standard library only. State is in memory.

## Main flows
- **Lease.** Go issues the free session for that country that has gone unused the longest. A session is ineligible if it was issued less than 10 seconds ago, if its IP is burned, or if it has less life left than the lease duration. When none qualifies, a new one is created: a session is the string `{user}-country-{cc}-session-{id}-lifetime-60` in the username, and creating one is free.
- **Report.** After every attempt the worker reports how it ended, and Go decides what to do with the session. Success resets strikes. After a captcha the session rests for 15 minutes and its IP is burned for half an hour; a second captcha retires the session. A proxy failure or a timeout costs a 30–60 second pause, and the third in a row retires the session. A repeated report is safe, and a late one does not touch someone else's lease.
- **Remaining life.** The provider does not report it, so Go computes it: from the first request, `min(lifetime − 2 min, 40 min)`.
- **Gateway health.** Status is computed from worker reports, which costs no traffic. Go also checks the gateway itself with a request that has no session: at startup and once a minute on a schedule, immediately after a request that failed at the gateway, and every 30 seconds while the gateway is down. One check is about 0.4 KB. After three failures in a row the gateway is treated as down: lease returns 503 `endpoint_down` and lets one probe request through every 10 seconds.

## Contracts
`POST /v1/leases` · `POST /v1/leases/{lease_id}/report` · `GET /v1/sessions` · `GET /v1/stats` · `GET /v1/endpoint/health` · `/healthz` · `/metrics`.
Fields, values, and reasons are in [proxy/docs/FLOW.md](../../proxy/docs/FLOW.md) §2. Who calls which address is in [docs/urls.md](../URLS).

## Quick check
```bash
curl -s -XPOST localhost:18090/v1/leases -d '{"country":"us","worker_id":"me","job_id":"t1"}'   # lease
# without Docker: cd proxy && cp .env.example .env (PROXY_USER/PASS) && make run
```
