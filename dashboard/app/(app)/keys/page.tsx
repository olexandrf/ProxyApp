"use client";

import { useState } from "react";
import { api, errorText, fmtAgo, useNow, usePoll } from "@/lib/client";

type Key = { id: number; name: string; prefix: string; last_used_at: string | null; revoked_at: string | null; created_at: string };

export default function Keys() {
  const now = useNow(5000);
  const keys = usePoll<Key[]>("keys", 10000);
  const [name, setName] = useState("");
  const [created, setCreated] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  async function create(e: React.FormEvent) {
    e.preventDefault();
    const r = await api<{ key: string }>("keys", { method: "POST", body: JSON.stringify({ name: name || "key" }) });
    if (r.ok) {
      setCreated(r.data.key);
      setName("");
      keys.reload();
    } else setError(errorText(r.data));
  }

  async function revoke(id: number) {
    await api(`keys/${id}`, { method: "DELETE" });
    keys.reload();
  }

  return (
    <>
      <h1>API keys</h1>
      <div className="card">
        <form className="row" onSubmit={create}>
          <input placeholder="key name" value={name} onChange={(e) => setName(e.target.value)} />
          <button>Create key</button>
        </form>
        {error && <div className="error">{error}</div>}
        {created && (
          <p>New key (shown once): <code>{created}</code></p>
        )}
      </div>
      <div className="card">
        <table>
          <thead><tr><th>Name</th><th>Prefix</th><th>Created</th><th>Last used</th><th>Status</th><th /></tr></thead>
          <tbody>
            {(keys.data || []).map((k) => (
              <tr key={k.id}>
                <td>{k.name}</td><td className="mono">{k.prefix}…</td><td>{fmtAgo(k.created_at, now)}</td>
                <td>{fmtAgo(k.last_used_at, now)}</td>
                <td>{k.revoked_at ? <span className="badge b-bad">revoked</span> : <span className="badge b-ok">active</span>}</td>
                <td>{!k.revoked_at && <button className="danger" onClick={() => revoke(k.id)}>Revoke</button>}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}
