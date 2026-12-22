import { cookies } from "next/headers";
import Link from "next/link";
import { redirect } from "next/navigation";
import { TOKEN_COOKIE } from "@/lib/server";
import LogoutButton from "./logout";

export const dynamic = "force-dynamic";

export default async function AppLayout({ children }: { children: React.ReactNode }) {
  if (!(await cookies()).get(TOKEN_COOKIE)) {
    redirect("/login");
  }
  return (
    <div className="shell">
      <nav className="nav">
        <div className="brand">SERP API</div>
        <Link href="/">Overview</Link>
        <Link href="/proxy">Proxy &amp; sessions</Link>
        <Link href="/playground">Playground</Link>
        <Link href="/keys">API keys</Link>
        <div className="spacer" />
        <LogoutButton />
      </nav>
      <main className="main">{children}</main>
    </div>
  );
}
