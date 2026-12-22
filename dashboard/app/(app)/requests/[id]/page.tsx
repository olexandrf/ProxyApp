"use client";

import { useParams } from "next/navigation";
import { useState } from "react";
import { fmtBytes, fmtMs, usePoll } from "@/lib/client";
import { Badge } from "@/lib/badge";

type Attempt = {
  n: number; session_id: string | null; exit_ip: string | null; mode: string; outcome: string;
  http_status: number | null; latency_ms: number; bytes: number; detail: string | null;
};
type Organic = { position: number; title: string; link: string; displayed_link: string; snippet: string; link_source: string };
type Detail = {
  id: string; query: string; country: string; language: string; page: number; status: string; error_code: string | null;
  latency_ms: number | null; attempts_count: number; final_session_id: string | null; fetch_mode: string | null;
  cache_hit: boolean; worker_id: string | null; source: string; created_at: string; finished_at: string | null;
  attempts: Attempt[];
  result: null | {
    has_raw_html: boolean; parser_version: string | null;
    parsed: { organic_results?: Organic[]; ads?: { title: string; link: string; displayed_link: string }[];
      related_questions?: { question: string }[]; related_searches?: { query: string }[] };
  };
};

export default function RequestPage() {
  const { id } = useParams<{ id: string }>();
  const { data: r, error } = usePoll<Detail>(`requests/${id}`, 2000);
  const [showJson, setShowJson] = useState(false);
  if (error) return <div className="error">{error}</div>;
  if (!r) return <div className="muted">Loading…</div>;
  const p = r.result?.parsed || {};

  return (
    <>
      <h1>“{r.query}” <Badge v={r.status} /></h1>
      <div className="grid two">
        <div className="card">
          <h2>Request</h2>
          <div className="kv">
            <div>ID</div><div className="mono">{r.id}</div>
            <div>Country / language / page</div><div>{r.country} / {r.language} / {r.page}</div>
            <div>Status</div><div><Badge v={r.status} /> {r.error_code}</div>
            <div>Total time</div><div>{fmtMs(r.latency_ms)}</div>
            <div>Attempts</div><div>{r.cache_hit ? "served from cache" : r.attempts_count}</div>
            <div>Fetch mode</div><div>{r.fetch_mode || "—"}</div>
            <div>Final session</div><div className="mono">{r.final_session_id || "—"}</div>
            <div>Worker</div><div className="mono">{r.worker_id || "—"}</div>
            <div>Source</div><div>{r.source}</div>
            <div>Created</div><div>{new Date(r.created_at).toLocaleString()}</div>
          </div>
          {r.result?.has_raw_html && (
            <p><a href={`/api/backend/requests/${r.id}/raw`} target="_blank">Raw HTML of the failed parse</a></p>
          )}
        </div>
        <div className="card">
          <h2>Attempts</h2>
          <table>
            <thead><tr><th>#</th><th>Session</th><th>Exit IP</th><th>Mode</th><th>Outcome</th><th>HTTP</th><th>Latency</th><th>Bytes</th></tr></thead>
            <tbody>
              {r.attempts.map((a) => (
                <tr key={a.n} title={a.detail || ""}>
                  <td>{a.n}</td><td className="mono">{a.session_id}</td><td className="mono">{a.exit_ip || "—"}</td>
                  <td>{a.mode}</td><td><Badge v={a.outcome} /></td><td>{a.http_status ?? "—"}</td>
                  <td>{fmtMs(a.latency_ms)}</td><td>{fmtBytes(a.bytes)}</td>
                </tr>
              ))}
              {r.attempts.length === 0 && <tr><td colSpan={8} className="muted">{r.status === "pending" ? "In progress…" : "No attempts"}</td></tr>}
            </tbody>
          </table>
        </div>
      </div>

      {r.result && (
        <div className="grid two">
          <div className="card">
            <h2>Organic results ({p.organic_results?.length || 0})</h2>
            {(p.organic_results || []).map((o) => (
              <div className="result" key={o.position}>
                <div className="t"><span className="muted">{o.position}.</span> <a href={o.link} target="_blank" rel="noreferrer">{o.title}</a></div>
                <div className="u">{o.displayed_link} <span className="muted">· {o.link_source}</span></div>
                <div className="muted">{o.snippet}</div>
              </div>
            ))}
          </div>
          <div className="card">
            <h2>Ads</h2>
            {(p.ads || []).map((a, i) => <div key={i}>{a.title} <span className="muted">· {a.displayed_link}</span></div>)}
            {!p.ads?.length && <div className="muted">none</div>}
            <h2 style={{ marginTop: 14 }}>People also ask</h2>
            {(p.related_questions || []).map((q, i) => <div key={i}>{q.question}</div>)}
            {!p.related_questions?.length && <div className="muted">none</div>}
            <h2 style={{ marginTop: 14 }}>Related searches</h2>
            {(p.related_searches || []).map((q, i) => <div key={i}>{q.query}</div>)}
            {!p.related_searches?.length && <div className="muted">none</div>}
          </div>
        </div>
      )}

      <button className="secondary" onClick={() => setShowJson(!showJson)}>{showJson ? "Hide" : "Show"} JSON</button>
      {showJson && <pre>{JSON.stringify(r, null, 2)}</pre>}
    </>
  );
}
