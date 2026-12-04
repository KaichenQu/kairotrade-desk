import { useEffect, useRef, useState } from "react";
import { getLang, ui } from "../../../i18n";
import { fetchDisclosures } from "../../../lib/disclosures";
import type { DisclosureDataset, DisclosureResponse } from "../../../lib/disclosures";

// Loads one dataset for the applied ticker; a newer load aborts the previous one, and a dataset switch clears
// the shown result before reloading.
export function useDisclosures(dataset: DisclosureDataset, appliedSymbol: string) {
  const [result, setResult] = useState<DisclosureResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const pending = useRef("");
  const controller = useRef<AbortController | null>(null);
  async function load(nextSymbol = appliedSymbol) {
    const key = `${dataset}:${nextSymbol}:${getLang()}`;
    if (pending.current === key && controller.current && !controller.current.signal.aborted) return;
    controller.current?.abort();
    pending.current = key;
    const current = new AbortController();
    controller.current = current;
    setLoading(true);
    setError("");
    try {
      const response = await fetchDisclosures(
        dataset,
        nextSymbol,
        current.signal,
      );
      if (!current.signal.aborted) setResult(response);
    } catch (failure) {
      if (!current.signal.aborted)
        setError(
          failure instanceof Error ? failure.message : ui("暂时无法读取披露数据。", "Disclosure data is unavailable right now."),
        );
    } finally {
      if (controller.current === current) pending.current = "";
      if (!current.signal.aborted) setLoading(false);
    }
  }

  useEffect(() => {
    setResult(null);
    void load();
    return () => controller.current?.abort();
  }, [dataset, appliedSymbol]);

  // Insights are localised by the server, so a language switch loads the same query again.
  const loadedLang = useRef(getLang());
  useEffect(() => {
    if (loadedLang.current === getLang()) return;
    loadedLang.current = getLang();
    void load();
  });

  return { result, setResult, loading, error, load };
}
