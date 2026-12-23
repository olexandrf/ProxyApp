"use client";

import { useCallback, useState } from "react";

// Cursor pagination. The server returns an opaque cursor for the next (older) page. Going back
// reuses the cursors of the pages already seen, so it works with APIs that only page forward.
// Page 1 has no cursor, so while it is shown, polling keeps it live.
export function useCursorPages() {
  const [stack, setStack] = useState<string[]>([]);
  const cursor = stack.length ? stack[stack.length - 1] : null;
  return {
    cursor,
    page: stack.length + 1,
    older: useCallback((next: string) => setStack((s) => [...s, next]), []),
    newer: useCallback(() => setStack((s) => s.slice(0, -1)), []),
    latest: useCallback(() => setStack([]), []),
  };
}

// "&cursor=…" for a page URL, or nothing on the first page.
export function cursorParam(cursor: string | null): string {
  return cursor ? `&cursor=${encodeURIComponent(cursor)}` : "";
}

export function Pager({
  pages, next, shown, total, unit,
}: {
  pages: ReturnType<typeof useCursorPages>;
  next: string | null | undefined;
  shown: number;
  total?: number;
  unit: string;
}) {
  return (
    <div className="row" style={{ justifyContent: "space-between", marginTop: 10 }}>
      <span className="muted">
        Page {pages.page} · {shown} {unit}
        {total !== undefined && ` of ${total}`}
        {pages.page === 1 ? " · live" : ""}
      </span>
      <span className="row">
        {pages.page > 2 && <button className="secondary" onClick={pages.latest}>Latest</button>}
        <button className="secondary" disabled={pages.page === 1} onClick={pages.newer}>← Newer</button>
        <button className="secondary" disabled={!next} onClick={() => next && pages.older(next)}>Older →</button>
      </span>
    </div>
  );
}
