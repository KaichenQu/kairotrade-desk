import { useEffect, useRef, useState, type ReactNode } from 'react';
import { LogOut } from 'lucide-react';
import { requireAccount, useAccountAccess } from '../lib/accountAccess';
import {
  cancelLocalModel, localClientStatus, connectLocalModel, disconnectLocalModel, isLocalModelHost, localModelStatus,
  providerLabel, setLocalClientConnection, setResearchProvider, useResearchProvider, type LocalModelStatus, type ResearchProvider,
} from '../lib/localModel';
import { Button } from './ui/button';
import { Segmented } from './ui/Segmented';

type Text = (zh: string, en: string) => string;

// Both local subscriptions (the OAuth one and the signed-in CLI one) in the settings model section.
export default function LocalSubscriptionSettings({ text }: { text: Text }) {
  return <><OAuthSubscription text={text} /><CliSubscription text={text} /></>;
}

// One settings row per subscription; the aria-label names the two apart, both share the visible title.
function SubscriptionCard({ label, title, status, action, children }: { label: string; title: string; status?: string; action?: ReactNode; children?: ReactNode }) {
  return (
    <div className="settings-row settings-subscription" role="group" aria-label={label}>
      <div className="settings-row-text"><span className="settings-row-label">{title}</span>{status && <p>{status}</p>}</div>
      {action}
      {children && <div className="settings-row-detail">{children}</div>}
    </div>
  );
}

function ConnectionModes({ text, items, provider, disabled }: { text: Text; items: { value: ResearchProvider; label: string }[]; provider: ResearchProvider; disabled: boolean }) {
  return (
    <fieldset className="settings-modes" disabled={disabled}>
      <Segmented label={text('研究连接', 'Research connection')} items={items} value={provider} onChange={value => setResearchProvider(value as ResearchProvider)} />
    </fieldset>
  );
}

function OAuthSubscription({ text }: { text: Text }) {
  const { authenticated } = useAccountAccess();
  const provider = useResearchProvider();
  const [status, setStatus] = useState<LocalModelStatus | null>(null);
  const [pending, setPending] = useState(false);
  const [canceling, setCanceling] = useState(false);
  const [error, setError] = useState('');
  const popup = useRef<Window | null>(null);
  const request = useRef<AbortController | null>(null);
  const timer = useRef<ReturnType<typeof setTimeout>>();

  useEffect(() => {
    if (!isLocalModelHost() || !authenticated) { setStatus(null); return; }
    let controller: AbortController;
    const reset = () => {
      controller?.abort();
      request.current?.abort();
      clearTimeout(timer.current);
      popup.current?.close();
      setStatus(null);
      setPending(false);
      setCanceling(false);
      setError('');
      controller = new AbortController();
      const current = controller;
      void localModelStatus(current.signal).then(next => {
        if (!current.signal.aborted) setStatus(next);
      }).catch(() => {});
    };
    reset();
    return () => {
      controller.abort();
      request.current?.abort();
      clearTimeout(timer.current);
      popup.current?.close();
    };
  }, [authenticated]);

  async function connect() {
    if (!requireAccount() || pending) return;
    const opened = window.open('about:blank', 'kairo-local-browser-connect', 'popup,width=520,height=700');
    if (!opened) { setError(text('请允许弹出授权窗口。', 'Allow the sign-in popup.')); return; }
    opened.opener = null;
    popup.current = opened;
    const controller = new AbortController();
    request.current = controller;
    setError('');
    setPending(true);
    try {
      const url = await connectLocalModel(controller.signal);
      if (controller.signal.aborted) return;
      opened.location.replace(url);
      const deadline = Date.now() + 180_000;
      const poll = async () => {
        try {
          const next = await localModelStatus(controller.signal);
          if (controller.signal.aborted) return;
          setStatus(next);
          if (next.connected) {
            setResearchProvider('local-browser');
            opened.close();
            setPending(false);
          } else if (opened.closed) {
            // Closed without finishing: end the pending state now and clear the half-open attempt on the service.
            setPending(false);
            setError(text('授权窗口已关闭，未完成连接。', 'The sign-in window was closed before it finished.'));
            void cancelLocalModel().catch(() => {});
          } else if (Date.now() > deadline) {
            setPending(false);
            setError(text('授权未完成，请重试。', 'Sign-in was not completed. Try again.'));
            opened.close();
          } else {
            timer.current = setTimeout(() => void poll(), 1500);
          }
        } catch (cause) { fail(cause); }
      };
      timer.current = setTimeout(() => void poll(), 1500);
    } catch (cause) { fail(cause); }

    function fail(cause: unknown) {
      if (controller.signal.aborted) return;
      opened?.close();
      setPending(false);
      setError(cause instanceof Error ? cause.message : text('连接失败。', 'Connection failed.'));
    }
  }

  async function disconnect() {
    if (!requireAccount() || pending) return;
    const controller = new AbortController();
    request.current = controller;
    setPending(true);
    setError('');
    try {
      const revoked = await disconnectLocalModel(controller.signal);
      if (!controller.signal.aborted) {
        setStatus(current => current && { ...current, connected: false });
        if (!revoked) setError(text('本机已断开，远端授权尚未确认撤销。', 'Disconnected locally; remote revocation was not confirmed.'));
      }
    } catch (cause) {
      if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : text('断开失败。', 'Disconnect failed.'));
    } finally { if (!controller.signal.aborted) setPending(false); }
  }

  async function cancel() {
    if (canceling) return;
    request.current?.abort();
    clearTimeout(timer.current);
    popup.current?.close();
    const controller = new AbortController();
    request.current = controller;
    setCanceling(true);
    try {
      await cancelLocalModel(controller.signal);
    } catch (cause) {
      if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : text('取消失败。', 'Cancel failed.'));
    } finally {
      if (!controller.signal.aborted) { setPending(false); setCanceling(false); }
    }
  }

  if (!status || !authenticated) return null;
  const title = text('本机订阅', 'Local subscription');
  const label = text('本机订阅（网页授权）', 'Local subscription (browser sign-in)');
  if (!status.available) return (
    <SubscriptionCard label={label} title={title} status={text('不可用', 'Unavailable')}>
      <p role="status">{status.reason || text('本机订阅暂不可用。', 'The local subscription is unavailable.')}</p>
    </SubscriptionCard>
  );
  return (
    <SubscriptionCard label={label} title={title} status={status.connected ? text('已连接', 'Connected') : text('未连接', 'Disconnected')}
      action={status.connected
        ? <Button variant="outline" size="icon" onClick={() => void disconnect()} disabled={pending} aria-label={text('断开本机订阅', 'Disconnect local subscription')}><LogOut size={16} aria-hidden="true" /></Button>
        : <Button variant="outline" disabled={canceling} onClick={() => pending ? void cancel() : void connect()}>{pending ? text('取消', 'Cancel') : text('连接', 'Connect')}</Button>}>
      {status.connected && <ConnectionModes text={text} provider={provider} disabled={pending} items={[{ value: 'server', label: providerLabel('server') }, { value: 'local-browser', label: text('使用本机订阅', 'Use local subscription') }]} />}
      {!status.connected && status.code === 'LOCAL_STORAGE_UNAVAILABLE' && status.reason && <p role="status">{status.reason}</p>}
      {error && <p className="settings-test-result err" role="alert">{error}</p>}
    </SubscriptionCard>
  );
}

function CliSubscription({ text }: { text: Text }) {
  const { authenticated } = useAccountAccess();
  const provider = useResearchProvider();
  const [status, setStatus] = useState<LocalModelStatus | null>(null);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  const request = useRef<AbortController>();

  useEffect(() => {
    if (!authenticated || !isLocalModelHost()) return;
    const reset = () => {
      request.current?.abort();
      const controller = new AbortController();
      request.current = controller;
      setStatus(null);
      setPending(false);
      setError('');
      void localClientStatus(controller.signal).then(next => {
        if (!controller.signal.aborted) setStatus(next);
      }).catch(() => {});
    };
    reset();
    return () => request.current?.abort();
  }, [authenticated]);

  async function connect(connected: boolean) {
    if (!requireAccount() || pending) return;
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setPending(true);
    setError('');
    try {
      await setLocalClientConnection(connected, controller.signal);
      const next = await localClientStatus(controller.signal);
      if (controller.signal.aborted) return;
      setStatus(next);
      if (connected && next.connected) setResearchProvider('local-client');
    } catch (cause) {
      if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : text('订阅连接失败。', 'Subscription connection failed.'));
    } finally { if (!controller.signal.aborted) setPending(false); }
  }

  const title = text('本机订阅', 'Local subscription');
  if (!isLocalModelHost() || !authenticated || !status?.available) return null;
  return (
    <SubscriptionCard label={text('本机订阅（本机客户端）', 'Local subscription (local client)')} title={title}
      status={status.connected ? text('已绑定此账号', 'Bound to this account') : text('使用已登录账号', 'Use your signed-in account')}
      action={<Button variant="outline" aria-busy={pending || undefined} disabled={!status.installed} onClick={() => void connect(!status.connected)}>{pending ? text('检查中…', 'Checking…') : status.connected ? text('断开', 'Disconnect') : text('连接订阅', 'Connect plan')}</Button>}>
      {!status.installed && <p>{text('先安装并登录本机客户端', 'Install and sign in to the local client first')}</p>}
      {status.connected && <ConnectionModes text={text} provider={provider} disabled={pending} items={[{ value: 'local-client', label: text('使用本机订阅', 'Use local subscription') }]} />}
      {error && <p className="settings-test-result err" role="alert">{error}</p>}
    </SubscriptionCard>
  );
}
