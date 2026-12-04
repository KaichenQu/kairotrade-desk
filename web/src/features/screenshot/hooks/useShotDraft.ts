import { useEffect, useState } from "react";
import { KEYS, readRaw, removeRaw, writeJSON } from "../../../lib/storage";

// A draft typed while signed out is stored under the signed-out owner; after the login return it is picked up once.
const SIGNED_OUT_DRAFT_KEY = `${KEYS.shotDraft.base}:signed-out`;

function readDraft(): { question: string; data: string } {
  try {
    const raw = readRaw(KEYS.shotDraft) ?? readRaw(KEYS.shotDraft, SIGNED_OUT_DRAFT_KEY);
    const value = raw ? JSON.parse(raw) : null;
    return {
      question: typeof value?.question === "string" ? value.question.slice(0, 2000) : "",
      data: typeof value?.data === "string" ? value.data.slice(0, 30000) : "",
    };
  } catch {
    return { question: "", data: "" };
  }
}

// The composer's price data and question, kept in this tab's session storage until sent or cleared.
// The draft is a convenience; the storage helpers never throw, so the pane works without storage.
export function useShotDraft(authenticated: boolean) {
  const [initialDraft] = useState(readDraft);
  const [ohlcText, setOhlcText] = useState(initialDraft.data);
  const [contextMsg, setContextMsg] = useState(initialDraft.question);
  useEffect(() => {
    if (ohlcText || contextMsg) writeJSON(KEYS.shotDraft, { question: contextMsg, data: ohlcText });
    else removeRaw(KEYS.shotDraft);
    if (authenticated) removeRaw(KEYS.shotDraft, SIGNED_OUT_DRAFT_KEY);
  }, [ohlcText, contextMsg, authenticated]);
  return { ohlcText, setOhlcText, contextMsg, setContextMsg };
}
