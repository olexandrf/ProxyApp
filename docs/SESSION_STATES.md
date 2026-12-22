# Proxy Session States

A session is a sticky ID that the service gives a worker in `proxy_url`. Its state is
available through `GET /v1/sessions` and can only be changed by proxy-service.

| State | Meaning | What happens next |
|---|---|---|
| `idle` | The session is free and can be leased. | It becomes `leased` when leased. It is skipped if it has too little lifetime remaining, was used too recently, has a penalized IP, or was excluded by the worker. |
| `leased` | The session is assigned to one worker/job until the lease expires. | A normal report returns it to `idle`; a penalizing report moves it to `cooling` or `retired`. A lease that expires without a report also returns the session to `idle`. |
| `cooling` | The session is temporarily unavailable after `captcha`, `proxy_error`, or `timeout`. | It returns to `idle` after `cooldown_until`. A session that would have too little lifetime left after the cooldown skips this state and is retired at once. |
| `retired` | The session will never be leased again. | It remains visible in the dashboard for 30 minutes, then is removed from memory. |

```text
idle ── lease ──> leased ── normal report / expired lease ──> idle
                     │
                     ├── js_challenge + keep_lease ──> leased
                     │
                     └── captcha / proxy_error / timeout ──> cooling ──> idle

leased ── geo_mismatch / repeated captcha / too many strikes /
          not enough lifetime left for a cooldown ──────────────> retired
idle   ── maximum age / maximum uses ───────────────────────────> retired
```

`ok` and `empty` reset strikes. The current worker never sends `keep_lease` or `geo_mismatch`,
so those paths are supported by Go but not used yet. It sends `unused` when the client's
deadline cut a page load short. `proxy_auth`, `consent`, `google_5xx`,
`parse_failed`, `unused`, and a regular `js_challenge` release the session without a
penalty. When the gateway is already known to be unavailable, `proxy_error` and
`timeout` do not penalize the session either: the failure is considered endpoint-wide,
not a problem with that particular IP.

Retirement reasons are `max_age`, `max_uses`, `short_life`, `captcha_repeat`,
`strikes`, and `geo_mismatch`.
