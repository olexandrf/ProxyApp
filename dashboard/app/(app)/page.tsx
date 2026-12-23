"use client";

import Link from "next/link";
import { fmtAgo, fmtMs, fmtPct, useNow, usePoll } from "@/lib/client";
import { Badge } from "@/lib/badge";
import { Pager, cursorParam, useCursorPages } from "@/lib/pager";

type Stats = {
  window_minutes: number; total: number; pending: number; success_rate: number | null;
  p50_ms: number | null; p95_ms: number | null; avg_attempts: number | null; cache_rate: number | null;
  queue_depth: number; workers_online: number;
  series: { ts: string; ok: number; failed: number }[];
};
type Req = {
  id: string; source: string; query: string; country: string; status: string; error_code: string | null;
  latency_ms: number | null; attempts_count: number; final_session_id: string | null; fetch_mode: string | null;
  cache_hit: boolean; created_at: string;
};
type ReqPage = { data: Req[]; next_cursor: string | null };
type Workers = { queue_depth: number; workers: Record<string, string>[] };

export default function Overview() {
  const now = useNow();
  const stats = usePoll<Stats>("stats?window=15", 3000);
  const pages = useCursorPages();
  const reqs = usePoll<ReqPage>(`requests?limit=20${cursorParam(pages.cursor)}`, 2000);
  const rows = reqs.data?.data || [];
  const workers = usePoll<Workers>("workers", 5000);
  const s = stats.data;
  const max = Math.max(1, ...(s?.series || []).map((b) => b.ok + b.failed));

  return (
    <>
      <h1>Overview <span className="muted" style={{ fontSize: 13 }}>· last 15 min · live</span></h1>
      {stats.error && <div className="error">{stats.error}</div>}
      <div className="grid tiles">
        <Tile label="Requests" value={s?.total ?? "—"} />
        <Tile label="Success rate" value={fmtPct(s?.success_rate)} />
        <Tile label="p50 latency" value={fmtMs(s?.p50_ms)} />
        <Tile label="p95 latency" value={fmtMs(s?.p95_ms)} />
        <Tile label="Avg attempts" value={s?.avg_attempts ?? "—"} />
        <Tile label="Cache hits" value={fmtPct(s?.cache_rate)} />
        <Tile label="Queue / in flight" value={`${s?.queue_depth ?? "—"} / ${s?.pending ?? "—"}`} />
        <Tile label="Workers online" value={s?.workers_online ?? "—"} />
      </div>

      <div className="grid two">
        <div className="card">
          <h2>Requests per minute</h2>
          <div className="bars">
            {(s?.series || []).map((b) => (
              <div className="col" key={b.ts} title={`${b.ok} ok, ${b.failed} failed`}>
                <div className="ok" style={{ height: `${(b.ok / max) * 70}px` }} />
                <div className="bad" style={{ height: `${(b.failed / max) * 70}px` }} />
              </div>
            ))}
          </div>
        </div>
        <div className="card">
          <h2>Workers</h2>
          <table>
            <thead><tr><th>Worker</th><th>Busy</th><th>Done</th><th>Failed</th><th>Browser</th><th>Seen</th></tr></thead>
            <tbody>
              {(workers.data?.workers || []).map((w) => (
                <tr key={w.id}>
                  <td className="mono">{w.id}</td><td>{w.busy}/{w.concurrency}</td><td>{w.jobs_done}</td>
                  <td>{w.jobs_failed}</td><td>{w.browser === "1" ? "yes" : "no"}</td><td>{fmtAgo(w.seen_at, now)}</td>
                </tr>
              ))}
              {workers.data && workers.data.workers.length === 0 && <tr><td colSpan={6} className="muted">No workers online</td></tr>}
            </tbody>
          </table>
        </div>
      </div>

      <div className="card">
        <h2>Recent searches</h2>
        {reqs.error && <div className="error">{reqs.error}</div>}
        <table>
          <thead>
            <tr><th>When</th><th>Query</th><th>Country</th><th>Status</th><th>Attempts</th><th>Latency</th><th>Mode</th><th>Session</th><th>Source</th></tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.id}>
                <td className="muted">{fmtAgo(r.created_at, now)}</td>
                <td><Link href={`/requests/${r.id}`}>{r.query}</Link></td>
                <td>{r.country}</td>
                <td><Badge v={r.status} /> {r.error_code && <span className="muted">{r.error_code}</span>}</td>
                <td>{r.cache_hit ? <span className="badge b-info">cache</span> : r.attempts_count}</td>
                <td>{fmtMs(r.latency_ms)}</td>
                <td>{r.fetch_mode || "—"}</td>
                <td className="mono">{r.final_session_id || "—"}</td>
                <td className="muted">{r.source}</td>
              </tr>
            ))}
            {reqs.data && rows.length === 0 && (
              <tr><td colSpan={9} className="muted">
                {pages.page === 1
                  ? <>No searches yet. Try the <Link href="/playground">playground</Link>.</>
                  : "No older searches."}
              </td></tr>
            )}
          </tbody>
        </table>
        <Pager pages={pages} next={reqs.data?.next_cursor} shown={rows.length} unit="searches" />
      </div>
    </>
  );
}

function Tile({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <div className="card tile" style={{ marginBottom: 0 }}>
      <div className="label">{label}</div>
      <div className="value">{value}</div>
    </div>
  );
}
