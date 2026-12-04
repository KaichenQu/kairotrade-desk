import { useCallback, useState } from "react";
import { fmtClock, ptParts } from "../../../lib/helpers";

export interface DockLog {
  time: string;
  msg: string;
  type: "ok" | "info" | "warn" | "err" | "sys";
}
export type AddLog = (msg: string, type?: DockLog["type"]) => void;

// The desk's research log: the last 200 lines, stamped with Pacific time.
export function useDockLog() {
  const [docklogs, setDocklogs] = useState<DockLog[]>([]);
  const addLog = useCallback<AddLog>((msg, type = "info") => {
    setDocklogs((previous) =>
      [...previous, { time: fmtClock(ptParts()), msg, type }].slice(-200),
    );
  }, []);
  return { docklogs, addLog };
}
