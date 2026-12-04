import { useCallback, useEffect, useRef, useState, type MutableRefObject } from "react";

export const PAGE_SIZE = 50;
export type RemovedKind = "entry" | "note";

// One server-paged list (journal entries or trade notes), loaded once the user is signed in.
// `gone` holds "kind:id" for rows being deleted or deleted in this mount; a late page must not bring them back.
export function usePagedList<T extends { id: string }>({ kind, authed, gone, fetchPage }: {
  kind: RemovedKind;
  authed: boolean | null;
  gone: MutableRefObject<Set<string>>;
  fetchPage: (limit: number, offset: number) => Promise<{ rows: T[]; hasMore: boolean }>;
}) {
  const [items, setItems] = useState<T[]>([]);
  const [error, setError] = useState("");
  const [failed, setFailed] = useState(false);
  const [more, setMore] = useState(false);
  const [loading, setLoading] = useState(false);
  // Raw rows fetched from the server so far: the offset of the next page (a create or delete reloads page 1).
  const offsetRef = useRef(0);
  // Request generation: every reset to page 1 bumps it, and a response from an older generation is dropped.
  // `busy` blocks a second page request while one of the current generation is in flight.
  const gen = useRef(0);
  const busy = useRef(false);

  const load = useCallback(async (next = false) => {
    if (next && busy.current) return;
    const current = next ? gen.current : ++gen.current;
    busy.current = true;
    if (!next) { offsetRef.current = 0; setMore(false); } // page 1 is reloading: no cursor and no load-more until it succeeds
    setLoading(true);
    setError("");
    setFailed(false);
    try {
      const offset = next ? offsetRef.current : 0;
      const result = await fetchPage(PAGE_SIZE, offset);
      if (current !== gen.current) return;
      offsetRef.current = offset + result.rows.length;
      const rows = result.rows.filter((x) => !gone.current.has(`${kind}:${x.id}`));
      setItems((prev) => (next ? [...prev, ...rows.filter((row) => !prev.some((item) => item.id === row.id))] : rows));
      setMore(result.hasMore);
    } catch {
      if (current === gen.current) setFailed(true);
    } finally {
      if (current === gen.current) {
        busy.current = false;
        setLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    if (authed) load();
  }, [authed, load]);

  return { items, setItems, error, setError, failed, more, loading, load };
}
