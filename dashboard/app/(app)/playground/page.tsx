"use client";

import Link from "next/link";
import { useState } from "react";
import { api, errorText, fmtMs } from "@/lib/client";

type PlayResp = {
  http_status: number;
  request_id: string;
  response: {
    error?: { code: string; message: string };
    search_metadata?: { status: string; total_time_ms: number; attempts: number; cached: boolean; fetch_mode: string | null };
    organic_results?: { position: number; title: string; link: string; displayed_link: string; snippet: string }[];
  };
};

export default function Playground() {
  const [q, setQ] = useState("coffee grinder");
  const [country, setCountry] = useState("us");
  const [hl, setHl] = useState("en");
  const [page, setPage] = useState(1);
  const [noCache, setNoCache] = useState(false);
  // Test mode: the worker opens Google directly from its own machine, without a proxy session.
  // The API accepts it only with SEARCH_TEST_MODE=true (on in the dev docker-compose override).
  const [testMode, setTestMode] = useState(false);
  const [busy, setBusy] = useState(false);
  const [res, setRes] = useState<PlayResp | null>(null);
  const [error, setError] = useState<string | null>(null);

  async function run(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const r = await api<PlayResp>("playground", {
      method: "POST",
      body: JSON.stringify({ q, country, hl, page, no_cache: noCache, ...(testMode ? { test: true } : {}) }),
    });
    setBusy(false);
    if (r.ok) setRes(r.data);
    else setError(errorText(r.data));
  }

  const meta = res?.response.search_metadata;

  return (
    <>
      <h1>Playground</h1>
      <div className="card">
        <form className="row" onSubmit={run}>
          <input style={{ minWidth: 280 }} value={q} onChange={(e) => setQ(e.target.value)} placeholder="query" />
          <select value={country} onChange={(e) => setCountry(e.target.value)}>
            {["us", "gb", "de", "fr"].map((c) => <option key={c}>{c}</option>)}
          </select>
          <input style={{ width: 60 }} value={hl} onChange={(e) => setHl(e.target.value)} />
          <input style={{ width: 60 }} type="number" min={1} max={10} value={page} onChange={(e) => setPage(Number(e.target.value))} />
          <label className="row"><input type="checkbox" checked={noCache} onChange={(e) => setNoCache(e.target.checked)} /> skip cache</label>
          <label className="row" title="Fetch directly from the worker's machine, without a ProxyScrape session. Local development only.">
            <input type="checkbox" checked={testMode} onChange={(e) => setTestMode(e.target.checked)} /> test mode (no proxy)
          </label>
          <button disabled={busy}>{busy ? "Searching…" : "Search"}</button>
        </form>
        {error && <div className="error" style={{ marginTop: 12 }}>{error}</div>}
      </div>

      {res && (
        <div className="card">
          <div className="row" style={{ marginBottom: 10 }}>
            <span>HTTP {res.http_status}</span>
            {meta && <span>{meta.status} · {fmtMs(meta.total_time_ms)} · {meta.cached ? "cache" : `${meta.attempts} attempt(s), ${meta.fetch_mode}`}</span>}
            {res.response.error && <span className="error">{res.response.error.code}: {res.response.error.message}</span>}
            <Link href={`/requests/${res.request_id}`}>details →</Link>
          </div>
          {(res.response.organic_results || []).map((o) => (
            <div className="result" key={o.position}>
              <div className="t"><span className="muted">{o.position}.</span> <a href={o.link} target="_blank" rel="noreferrer">{o.title}</a></div>
              <div className="u">{o.displayed_link}</div>
              <div className="muted">{o.snippet}</div>
            </div>
          ))}
          <pre>{JSON.stringify(res.response, null, 2)}</pre>
        </div>
      )}
    </>
  );
}
