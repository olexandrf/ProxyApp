"use client";

import { useState } from "react";

export default function Login() {
  const [email, setEmail] = useState("demo@example.com");
  const [password, setPassword] = useState("password");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const r = await fetch("/api/session", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ email, password }),
    });
    setBusy(false);
    if (r.ok) {
      window.location.href = "/";
    } else {
      const d = await r.json().catch(() => ({}));
      setError(d?.error?.message || d?.message || "Login failed");
    }
  }

  return (
    <div className="login card">
      <h1>SERP API</h1>
      <form onSubmit={submit}>
        <input value={email} onChange={(e) => setEmail(e.target.value)} placeholder="email" autoComplete="username" />
        <input value={password} onChange={(e) => setPassword(e.target.value)} type="password" placeholder="password"
          autoComplete="current-password" />
        {error && <div className="error">{error}</div>}
        <button disabled={busy} style={{ width: "100%" }}>{busy ? "Signing in…" : "Sign in"}</button>
      </form>
      <p className="muted">Demo: demo@example.com / password</p>
    </div>
  );
}
