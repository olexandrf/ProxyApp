// Server-only helpers: the dashboard talks to Laravel from the Next.js server, so the
// Sanctum token stays in an httpOnly cookie and never reaches browser JavaScript.
export const TOKEN_COOKIE = "serp_token";

export function laravelUrl(path: string): string {
  const base = (process.env.LARAVEL_URL || "http://localhost:8000").replace(/\/$/, "");
  return `${base}${path}`;
}
