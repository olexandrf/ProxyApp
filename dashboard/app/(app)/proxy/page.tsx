"use client";

import { useState } from "react";
import { fmtAgo, fmtBytes, fmtLeft, fmtMs, fmtPct, useNow, usePoll } from "@/lib/client";
import { Badge } from "@/lib/badge";
import { Pager, cursorParam, useCursorPages } from "@/lib/pager";

type Health = {
  status: string; reason: string | null; success_rate: number | null; p50_ms: number; p95_ms: number;
  last_check_at: string | null; last_probe_at: string | null; last_error: string | null; consecutive_failures: number;
  history: { ts: string; ok: boolean; latency_ms: number; source: string; exit_ip?: string; error?: string }[];
};
type ProxyStats = {
  by_state: Record<string, number>; penalized_ips: number;
  window_5m: { leases: number; outcomes: Record<string, number>; success_rate: number | null; p50_ms: number; p95_ms: number;
    leases_expired: number; pool_exhausted: number; gateway_blocked: number; bytes: number };
  probes: Record<string, { count: number; failures: number; bytes: number }>;
};
type Session = {
  id: string; country: string; state: string; reason: string | null; exit_ip: string | null;
  remaining_life_sec: number; session_expires_at: string; cooldown_until: string | null; uses: number;
  successes: number; strikes: number; leased_by: { worker_id: string; job_id: string } | null; last_used_at: string | null;
  p50_ms: number; bytes: number;
};
const STATES = ["idle", "leased", "cooling", "retired"];

export default function ProxyPage() {
  const now = useNow();
  const health = usePoll<Health>("proxy/health", 3000);
  const stats = usePoll<ProxyStats>("proxy/stats", 3000);
  const [state, setState] = useState("");
  const pages = useCursorPages();
  const sessions = usePoll<{ items: Session[]; total: number; next_cursor: string | null }>(
    `proxy/sessions?limit=50${state ? `&state=${state}` : ""}${cursorParam(pages.cursor)}`, 2500);
  const rows = sessions.data?.items || [];
  const h = health.data;
  const st = stats.data;
  const maxLat = Math.max(1, ...(h?.history || []).map((x) => x.latency_ms));

  return (
    <>
      <h1>Proxy &amp; sessions <span className="muted" style={{ fontSize: 13 }}>· Go proxy-service · live</span></h1>
      {health.error && <div className="error">proxy-service: {health.error}</div>}
      <div className="grid two">
        <div className="card">
          <h2>Gateway health</h2>
          <div className="row" style={{ marginBottom: 10 }}>
            <Badge v={h?.status} /> {h?.reason && <span className="muted">{h.reason}</span>}
          </div>
          <div className="kv">
            <div>Success rate (window)</div><div>{fmtPct(h?.success_rate)}</div>
            <div>p50 / p95</div><div>{fmtMs(h?.p50_ms)} / {fmtMs(h?.p95_ms)}</div>
            <div>Last sample</div><div>{fmtAgo(h?.last_check_at, now)}</div>
            <div>Last health check</div><div>{fmtAgo(h?.last_probe_at, now)}</div>
            <div>Failures in a row</div><div>{h?.consecutive_failures ?? "—"}</div>
            <div>Last error</div><div>{h?.last_error || "—"}</div>
          </div>
          <div className="bars" style={{ marginTop: 12 }} title="latest samples: green ok, red failed; height = latency">
            {(h?.history || []).map((x, i) => (
              <div className="col" key={i} title={`${x.source} ${x.ok ? "ok" : x.error} ${x.latency_ms} ms ${x.exit_ip || ""}`}>
                <div className={x.ok ? "ok" : "bad"} style={{ height: `${Math.max(4, (x.latency_ms / maxLat) * 70)}px`, opacity: x.source === "active" ? 1 : 0.55 }} />
              </div>
            ))}
          </div>
          <div className="muted" style={{ fontSize: 12 }}>
            Faded bars: worker reports (free). Bright bars: our health checks — every minute, right after a failed
            request, and every 30 s while the gateway is down.
          </div>
        </div>

        <div className="card">
          <h2>Pool (last 5 min)</h2>
          <div className="row" style={{ marginBottom: 10 }}>
            {STATES.map((s) => <span key={s}><Badge v={s} /> {st?.by_state?.[s] ?? 0}</span>)}
          </div>
          <div className="kv">
            <div>Leases</div><div>{st?.window_5m.leases ?? "—"}</div>
            <div>Success rate</div><div>{fmtPct(st?.window_5m.success_rate)}</div>
            <div>Outcomes</div><div>{Object.entries(st?.window_5m.outcomes || {}).map(([k, v]) => <span key={k}><Badge v={k} /> {v} </span>)}</div>
            <div>Leases expired</div><div>{st?.window_5m.leases_expired ?? "—"}</div>
            <div>Pool exhausted (503)</div><div>{st?.window_5m.pool_exhausted ?? "—"}</div>
            <div>Penalized exit IPs</div><div>{st?.penalized_ips ?? "—"}</div>
            <div>Traffic by workers</div><div>{fmtBytes(st?.window_5m.bytes)}</div>
            <div>Health check traffic (total)</div>
            <div>{st?.probes?.health?.count ?? 0} × = {fmtBytes(st?.probes?.health?.bytes)}</div>
          </div>
        </div>
      </div>

      <div className="card">
        <div className="row" style={{ justifyContent: "space-between" }}>
          <h2>Sessions ({sessions.data?.total ?? 0})</h2>
          <select value={state} onChange={(e) => { setState(e.target.value); pages.latest(); }}>
            <option value="">all states</option>
            {STATES.map((s) => <option key={s}>{s}</option>)}
          </select>
        </div>
        <table>
          <thead>
            <tr><th>Session</th><th>Country</th><th>State</th><th>Exit IP</th><th>Life left</th><th>Cooldown</th>
              <th>Uses / ok / strikes</th><th>p50</th><th>Leased by</th><th>Last used</th></tr>
          </thead>
          <tbody>
            {rows.map((s) => (
              <tr key={s.id}>
                <td className="mono">{s.id}</td>
                <td>{s.country}</td>
                <td><Badge v={s.state} /> {s.reason && <span className="muted">{s.reason}</span>}</td>
                <td className="mono">{s.exit_ip || "—"}</td>
                <td>{s.state === "retired" ? "—" : fmtLeft(s.session_expires_at, now)}</td>
                <td>{s.cooldown_until ? fmtLeft(s.cooldown_until, now) : "—"}</td>
                <td>{s.uses} / {s.successes} / {s.strikes}</td>
                <td>{fmtMs(s.p50_ms || null)}</td>
                <td className="mono">{s.leased_by ? `${s.leased_by.worker_id}` : "—"}</td>
                <td className="muted">{fmtAgo(s.last_used_at, now)}</td>
              </tr>
            ))}
            {sessions.data && rows.length === 0 && (
              <tr><td colSpan={10} className="muted">{pages.page === 1 ? "No sessions yet." : "No older sessions."}</td></tr>
            )}
          </tbody>
        </table>
        <Pager pages={pages} next={sessions.data?.next_cursor} shown={rows.length} total={sessions.data?.total} unit="sessions" />
      </div>
    </>
  );
}
