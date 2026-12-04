import { useEffect, useRef, type Dispatch, type MutableRefObject, type SetStateAction } from "react";
import { BROKERS } from "../../../lib/connectionCatalog";
import {
  cancelPlaidConnection,
  completePlaidConnection,
  loadPlaidLink,
  resumePlaidConnection,
  type ConnectionProvider,
  type ProviderStatus,
} from "../../../lib/connections";
import { KEYS, physicalKey, storageArea } from "../../../lib/storage";
import { ui } from "../../../i18n";

// The pending Plaid attempt survives the OAuth redirect in session storage. Raw Storage calls: a blocked store throws
// exactly as it did before the split.
const attemptStore = () => storageArea(KEYS.plaidAttempt.area);
export const saveAttempt = (broker: string, attemptId: string) =>
  attemptStore().setItem(physicalKey(KEYS.plaidAttempt), JSON.stringify({ broker, attemptId }));
export const clearAttempt = () => attemptStore().removeItem(physicalKey(KEYS.plaidAttempt));

// Call after useReturnBanner: its teardown runs after the page is marked unmounted, as before the split.
export function usePlaidLink({ authenticated, mounted, setError, setNotice, setBusy, setStatuses }: {
  authenticated: boolean;
  mounted: MutableRefObject<boolean>;
  setError: (message: string) => void;
  setNotice: (message: string) => void;
  setBusy: (busy: string) => void;
  setStatuses: Dispatch<SetStateAction<Partial<Record<ConnectionProvider, ProviderStatus>>>>;
}) {
  const plaidHandlerRef = useRef<{ destroy(): void } | null>(null);
  const plaidResumeStarted = useRef(false);

  useEffect(() => () => {
    plaidHandlerRef.current?.destroy();
    plaidHandlerRef.current = null;
  }, [authenticated]);
  useEffect(() => {
    if (!authenticated || plaidResumeStarted.current) return;
    const query = new URLSearchParams(window.location.search);
    if (!query.has("oauth_state_id")) return;
    plaidResumeStarted.current = true;
    const saved = attemptStore().getItem(physicalKey(KEYS.plaidAttempt));
    clearAttempt();
    if (!saved || query.size !== 1 || !query.get("oauth_state_id")) {
      setError(ui("Plaid 授权会话已失效，请重新连接。", "The Plaid authorization session expired. Reconnect."));
      return;
    }
    let attempt: { broker: string; attemptId: string };
    try {
      attempt = JSON.parse(saved);
      if (!BROKERS.some((broker) => broker.id === attempt.broker) || !/^[a-f0-9]{64}$/.test(attempt.attemptId))
        throw new Error("invalid attempt");
    } catch {
      setError(ui("Plaid 授权会话已失效，请重新连接。", "The Plaid authorization session expired. Reconnect."));
      return;
    }
    const receivedRedirectUri = window.location.href;
    void resumePlaidConnection(attempt.broker, attempt.attemptId)
      .then(({ linkToken }) => {
        window.history.replaceState(null, "", "/connections");
        return openPlaid(attempt.broker, attempt.attemptId, linkToken, receivedRedirectUri);
      })
      .catch((err) => {
        if (mounted.current) setError(err instanceof Error ? err.message : ui("Plaid 授权会话已失效，请重新连接。", "The Plaid authorization session expired. Reconnect."));
      });
  }, [authenticated]);

  async function openPlaid(brokerId: string, attemptId: string, linkToken: string, receivedRedirectUri?: string) {
    const plaid = await loadPlaidLink();
    if (!mounted.current) return;
    let settled = false;
    const handler = plaid.create({
      token: linkToken,
      ...(receivedRedirectUri ? { receivedRedirectUri } : {}),
      onSuccess: (token) => {
        if (settled) return;
        settled = true;
        clearAttempt();
        if (!mounted.current) { handler.destroy(); return; }
        void completePlaidConnection(brokerId, token, attemptId)
          .then((status) => {
            if (!mounted.current) return;
            setStatuses((previous) => ({ ...previous, plaid: status }));
            setNotice(ui("服务端已核对 Plaid 授权结果。", "The server verified the Plaid authorization result."));
          })
          .catch((err) => {
            if (mounted.current) setError(err.message || ui("无法核对 Plaid 授权结果。", "Could not verify the Plaid authorization result."));
          })
          .finally(() => {
            handler.destroy();
            if (mounted.current) setBusy("");
          });
      },
      onExit: (linkError) => {
        if (settled) return;
        settled = true;
        clearAttempt();
        handler.destroy();
        void cancelPlaidConnection(brokerId, attemptId)
          .then((status) => {
            if (mounted.current) setStatuses((previous) => ({ ...previous, plaid: status }));
          })
          .catch(() => {
            if (mounted.current) setError(ui("授权窗口已关闭，请重新检查。", "The authorization window closed. Check again."));
          });
        if (mounted.current) {
          setBusy("");
          if (linkError) setError(linkError.display_message || ui("Plaid 授权未完成。", "Plaid authorization was not completed."));
          else setNotice(ui("已取消授权。", "Authorization cancelled."));
        }
      },
    });
    plaidHandlerRef.current = handler;
    handler.open();
  }

  return { openPlaid };
}
