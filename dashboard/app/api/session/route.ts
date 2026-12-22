import { cookies } from "next/headers";
import { NextResponse } from "next/server";
import { laravelUrl, TOKEN_COOKIE } from "@/lib/server";

// POST: log in through Laravel and keep the token in an httpOnly cookie.
export async function POST(req: Request) {
  const body = await req.json();
  const r = await fetch(laravelUrl("/api/auth/login"), {
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify(body),
  });
  const data = await r.json().catch(() => ({}));
  if (!r.ok) {
    return NextResponse.json(data, { status: r.status });
  }
  const jar = await cookies();
  jar.set(TOKEN_COOKIE, data.token, { httpOnly: true, sameSite: "lax", path: "/", maxAge: 60 * 60 * 24 * 7 });
  return NextResponse.json({ user: data.user });
}

// DELETE: log out.
export async function DELETE() {
  const jar = await cookies();
  const token = jar.get(TOKEN_COOKIE)?.value;
  if (token) {
    await fetch(laravelUrl("/api/dashboard/logout"), {
      method: "POST",
      headers: { Authorization: `Bearer ${token}`, Accept: "application/json" },
    }).catch(() => undefined);
  }
  jar.delete(TOKEN_COOKIE);
  return NextResponse.json({ ok: true });
}
