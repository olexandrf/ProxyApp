const CLASS: Record<string, string> = {
  success: "b-ok", ok: "b-ok", empty: "b-ok", healthy: "b-ok", idle: "b-ok",
  pending: "b-info", leased: "b-info", unknown: "b-muted",
  degraded: "b-warn", cooling: "b-warn", js_challenge: "b-warn", consent: "b-warn", timeout: "b-warn",
  failed: "b-bad", down: "b-bad", retired: "b-muted", captcha: "b-bad", proxy_error: "b-bad",
  proxy_auth: "b-bad", parse_failed: "b-bad", geo_mismatch: "b-bad", google_5xx: "b-warn",
};

export function Badge({ v }: { v: string | null | undefined }) {
  if (!v) return <span className="badge b-muted">—</span>;
  return <span className={`badge ${CLASS[v] || ""}`}>{v}</span>;
}
