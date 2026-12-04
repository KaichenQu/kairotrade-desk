import { useState } from "react";
import { KEYS, OWNER_RESEARCH_DATA, physicalKey, readJSON, removeRaw, type StoreKey } from "../../../lib/storage";

function storedCount(key: StoreKey) {
  const value = readJSON(key, []);
  return Array.isArray(value) ? value.length : 0;
}

// Counts of the current owner's research data in this browser, and the "clear local research data" action.
export function useLocalResearchData() {
  const [storageCounts, setStorageCounts] = useState(() => ({
    research: storedCount(KEYS.researchHistory),
  }));
  const [clearState, setClearState] = useState<"idle" | "confirm" | "done">("idle");

  function handleClearLocalData() {
    OWNER_RESEARCH_DATA.forEach((key) => removeRaw(key)); // Blocked storage holds nothing to clear.
    setStorageCounts({ research: 0 });
    setClearState("done");
    // Not an owner change: the shell stays mounted, so the research workspace and run store re-read through this event.
    window.dispatchEvent(new Event("kairo-private-owner-change"));
    window.dispatchEvent(
      new CustomEvent("kairo-watchlist-change", { detail: physicalKey(KEYS.watchlistFavs) }),
    );
  }

  return { storageCounts, clearState, setClearState, handleClearLocalData };
}

export type LocalResearchData = ReturnType<typeof useLocalResearchData>;
