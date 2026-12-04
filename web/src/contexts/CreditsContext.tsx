import {
  createContext,
  useContext,
  useState,
  useCallback,
  useEffect,
  useRef,
  ReactNode,
} from "react";
import { fetchCredits, CreditsInfo } from "../lib/api";
import { requireAccount, useAccountAccess } from "../lib/accountAccess";
import { getResearchProvider, setResearchProvider } from "../lib/localModel";
import { privateStorageKey } from "../lib/privateStorage";

export type TopUpSection = 'max' | null;

interface CreditsContextValue {
  credits: CreditsInfo | null;
  refresh: () => void;
  showTopUp: boolean;
  setShowTopUp: (v: boolean) => void;
  topUpSection: TopUpSection;
  openTopUp: (section?: 'max') => void;
  oocState: { balance: number; need: number; balanceUnits?: number; needUnits?: number } | null;
  triggerOutOfCredits: (balance: number, need: number, balanceUnits?: number, needUnits?: number) => void;
  dismissOutOfCredits: () => void;
}

const CreditsContext = createContext<CreditsContextValue>({
  credits: null,
  refresh: () => {},
  showTopUp: false,
  setShowTopUp: () => {},
  topUpSection: null,
  openTopUp: () => {},
  oocState: null,
  triggerOutOfCredits: () => {},
  dismissOutOfCredits: () => {},
});

// Poll only after App confirms a real account session.
export function CreditsProvider({ children }: { children: ReactNode }) {
  const { authenticated } = useAccountAccess();
  const [credits, setCredits] = useState<CreditsInfo | null>(null);
  const [showTopUp, setShowTopUp] = useState(false);
  const [topUpSection, setTopUpSection] = useState<TopUpSection>(null);
  const requestTopUp = useCallback((value: boolean) => {
    if (!value || requireAccount()) {
      setTopUpSection(null);
      setShowTopUp(value);
    }
  }, []);
  const openTopUp = useCallback((section?: 'max') => {
    if (!requireAccount()) return;
    setTopUpSection(section ?? null);
    setShowTopUp(true);
  }, []);

  // Lib code (apiFailure) asks for pricing through this event, like kairo:open-settings.
  useEffect(() => {
    const open = (event: Event) => openTopUp((event as CustomEvent).detail?.section === 'max' ? 'max' : undefined);
    window.addEventListener('kairo:open-topup', open);
    return () => window.removeEventListener('kairo:open-topup', open);
  }, [openTopUp]);
  const [oocState, setOocState] = useState<{
    balance: number;
    need: number;
    balanceUnits?: number;
    needUnits?: number;
  } | null>(null);
  const settlementTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const requestRef = useRef(0);

  const isAuthed = authenticated;

  // The advanced option is a Max feature: once the plan is known and is not Max (it expired), a stored choice falls back to the site model.
  useEffect(() => {
    if (credits && credits.plan !== "max" && getResearchProvider() === "kairo-high") setResearchProvider("server");
  }, [credits]);

  // Resolves false only when the request failed, so the poll can back off.
  const refresh = useCallback((): Promise<boolean> => {
    if (!isAuthed) return Promise.resolve(true);
    const owner = privateStorageKey("kairo-usage");
    const request = ++requestRef.current;
    return fetchCredits()
      .then((value) => {
        if (request === requestRef.current && privateStorageKey("kairo-usage") === owner)
          setCredits(value);
        return true;
      })
      .catch(() => false);
  }, [isAuthed]);

  useEffect(() => {
    const reset = () => {
      if (settlementTimerRef.current) clearTimeout(settlementTimerRef.current);
      settlementTimerRef.current = null;
      requestRef.current++;
      setCredits(null);
      setOocState(null);
      setShowTopUp(false);
      setTopUpSection(null);
      refresh();
    };
    window.addEventListener("kairo-private-owner-change", reset);
    return () =>
      window.removeEventListener("kairo-private-owner-change", reset);
  }, [refresh]);

  useEffect(() => {
    const usageChanged = (event: Event) => {
      refresh();
      if (!(event instanceof CustomEvent) || !event.detail?.settling) return;
      if (settlementTimerRef.current) clearTimeout(settlementTimerRef.current);
      // Cancellation can reach the browser before the server's five-second release finishes.
      settlementTimerRef.current = setTimeout(() => {
        settlementTimerRef.current = null;
        refresh();
      }, 6000);
    };
    window.addEventListener('kairo-usage-change', usageChanged);
    return () => {
      window.removeEventListener('kairo-usage-change', usageChanged);
      if (settlementTimerRef.current) clearTimeout(settlementTimerRef.current);
      settlementTimerRef.current = null;
    };
  }, [refresh]);

  const triggerOutOfCredits = useCallback((balance: number, need: number, balanceUnits?: number, needUnits?: number) => {
    setOocState({ balance, need, balanceUnits, needUnits });
  }, []);

  const dismissOutOfCredits = useCallback(() => setOocState(null), []);

  // Poll every 2 min (doubling up to 10 min while requests fail); refresh immediately when auth state changes,
  // pause while the tab is hidden and refresh once when it is shown again.
  useEffect(() => {
    if (!isAuthed) {
      setCredits(null);
      return;
    }
    let delay = 120_000;
    let generation = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const run = async () => {
      const current = ++generation;
      const ok = await refresh();
      if (current !== generation) return;
      delay = ok ? 120_000 : Math.min(delay * 2, 600_000);
      if (!document.hidden) timer = setTimeout(run, delay);
    };
    const visibility = () => {
      clearTimeout(timer);
      if (!document.hidden) void run();
    };
    void run();
    document.addEventListener("visibilitychange", visibility);
    return () => {
      generation++;
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", visibility);
    };
  }, [isAuthed, refresh]);

  return (
    <CreditsContext.Provider
      value={{
        credits,
        refresh,
        showTopUp,
        setShowTopUp: requestTopUp,
        topUpSection,
        openTopUp,
        oocState,
        triggerOutOfCredits,
        dismissOutOfCredits,
      }}
    >
      {children}
    </CreditsContext.Provider>
  );
}

export function useCredits() {
  return useContext(CreditsContext);
}
