import { cookies } from "next/headers";
import { laravelUrl, TOKEN_COOKIE } from "@/lib/server";

// Forwards /api/backend/<path> to Laravel /api/dashboard/<path> with the user's token.
async function forward(req: Request, ctx: { params: Promise<{ path: string[] }> }) {
  const { path } = await ctx.params;
  const token = (await cookies()).get(TOKEN_COOKIE)?.value;
  if (!token) {
    return Response.json({ error: { code: "unauthenticated" } }, { status: 401 });
  }
  const search = new URL(req.url).search;
  const hasBody = !["GET", "HEAD"].includes(req.method);
  const r = await fetch(laravelUrl(`/api/dashboard/${path.map(encodeURIComponent).join("/")}${search}`), {
    method: req.method,
    headers: {
      Authorization: `Bearer ${token}`,
      Accept: "application/json",
      ...(hasBody ? { "Content-Type": "application/json" } : {}),
    },
    body: hasBody ? await req.text() : undefined,
    cache: "no-store",
  });
  return new Response(r.body, {
    status: r.status,
    headers: { "Content-Type": r.headers.get("Content-Type") || "application/json" },
  });
}

export { forward as GET, forward as POST, forward as PATCH, forward as DELETE };
