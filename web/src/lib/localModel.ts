import { useSyncExternalStore } from 'react';
import { ApiError, apiJSON } from './apiOrigin';
import { LOCAL_MODEL_COPY } from './errorCopy';
import { KEYS, physicalKey, readRaw, storageArea } from './storage';
import { ui } from '../i18n';

export type ResearchProvider = 'server' | 'local-browser' | 'local-client' | 'byok' | 'kairo-high';
export interface LocalModelStatus {
  available: boolean;
  connected: boolean;
  reason?: string;
  code?: string;
  installed?: boolean;
}

// Messages without a known code are shown as sent.
const localMessage = (code: unknown, message: unknown, fallback: string) =>
  (typeof code === 'string' && LOCAL_MODEL_COPY[code]?.()) || (typeof message === 'string' && message) || fallback;

class LocalModelError extends Error {
  constructor(message: string, readonly data: LocalReply) { super(message); }
}

const CHANGE_EVENT = 'kairo-research-provider-change';

export function isLocalModelHost(): boolean {
  return window.location.protocol === 'http:' &&
    ['localhost', '127.0.0.1', '[::1]'].includes(window.location.hostname);
}

// Every provider's label lives here; `local` providers are the subscriptions that only work on the user's own computer.
const PROVIDERS = {
  server: { label: () => ui('kairo-low', 'kairo-low'), local: false },
  byok: { label: () => ui('自带 API', 'Your API'), local: false },
  'kairo-high': { label: () => ui('kairo-high', 'kairo-high'), local: false },
  'local-browser': { label: () => ui('本机订阅（网页授权）', 'Local subscription (browser sign-in)'), local: true },
  'local-client': { label: () => ui('本机订阅（本机客户端）', 'Local subscription (local client)'), local: true },
} satisfies Record<ResearchProvider, { label: () => string; local: boolean }>;

export const providerLabel = (provider: ResearchProvider) => PROVIDERS[provider].label();

// FNV-1a: lets the pre-rename ids be recognised without the bundle spelling them.
const fnv1a = (value: string) => {
  let hash = 0x811c9dc5;
  for (let i = 0; i < value.length; i++) hash = Math.imul(hash ^ value.charCodeAt(i), 0x01000193) >>> 0;
  return hash;
};

// shortcut: maps pre-rename ids by hash, remove one release after the server stops accepting them
const LEGACY_PROVIDERS: Record<number, ResearchProvider> = {
  2692908486: 'kairo-high',
  3570262116: 'local-browser',
  3791422743: 'local-client',
};

const currentProvider = (value: string | null): ResearchProvider | undefined =>
  !value ? undefined
    : Object.prototype.hasOwnProperty.call(PROVIDERS, value) ? value as ResearchProvider
      : LEGACY_PROVIDERS[fnv1a(value)];

// shortcut: accepts pre-rename ids, remove one release after the web stops sending them
export const isHighProvider = (item: { id: string }) => currentProvider(item.id) === 'kairo-high';

// Providers the connection select offers: a local subscription needs the local host and either a ready server report or to be the current choice; the advanced option when the server lists it, or while capabilities have not loaded and it is the stored choice.
export function selectableProviders(current: ResearchProvider, reported?: { id: string; available: boolean }[], serverReported?: { id: string }[], loaded = false): ResearchProvider[] {
  return (Object.keys(PROVIDERS) as ResearchProvider[]).filter(id =>
    id === 'kairo-high' ? serverReported ? serverReported.some(isHighProvider) : current === 'kairo-high' && !loaded
      : !PROVIDERS[id].local || (isLocalModelHost() && (reported?.some(item => currentProvider(item.id) === id && item.available) || current === id)));
}

export function getResearchProvider(): ResearchProvider {
  const value = currentProvider(readRaw(KEYS.researchProvider));
  if (value === 'byok' || value === 'kairo-high') return value;
  return isLocalModelHost() && (value === 'local-browser' || value === 'local-client') ? value : 'server';
}

// Not caught: a blocked write must not announce a provider change that did not persist.
export function setResearchProvider(provider: ResearchProvider): void {
  storageArea(KEYS.researchProvider.area).setItem(physicalKey(KEYS.researchProvider), currentProvider(provider) ?? 'server');
  window.dispatchEvent(new Event(CHANGE_EVENT));
}

function subscribe(listener: () => void) {
  const events = [CHANGE_EVENT, 'storage', 'kairo-private-owner-change'];
  events.forEach(event => window.addEventListener(event, listener));
  return () => events.forEach(event => window.removeEventListener(event, listener));
}

export function useResearchProvider(): ResearchProvider {
  return useSyncExternalStore(subscribe, getResearchProvider);
}

interface LocalReply { available?: boolean; connected?: boolean; installed?: boolean; revoked?: boolean; reason?: string; code?: string; authorizationUrl?: string }

async function localRequest(path: string, method = 'GET', signal?: AbortSignal) {
  if (!isLocalModelHost()) throw new Error(ui('本机订阅仅支持在本机运行。', 'Local plans only work on your own computer.'));
  try {
    return (await apiJSON<LocalReply>(`/api/local-model/${path}`, { method, signal }, { signIn: false })) ?? {};
  } catch (failure) {
    if (!(failure instanceof ApiError) || !failure.status) throw failure;
    const { data } = failure;
    throw new LocalModelError(localMessage(data.code, data.error, ui('订阅连接暂时不可用。', 'The subscription connection is unavailable.')), data as LocalReply);
  }
}

export async function localModelStatus(signal?: AbortSignal): Promise<LocalModelStatus> {
  const data = await localRequest('status', 'GET', signal).catch((failure) => {
    // 401/403 answer `{available:false, reason}`: unavailable with a reason. Anything else (a 404 in production) rejects.
    if (failure instanceof LocalModelError && failure.data.available === false && failure.data.reason) return failure.data;
    throw failure;
  });
  return {
    available: data.available === true,
    connected: data.connected === true,
    reason: localMessage(data.code, data.reason, '') || undefined,
    code: data.code,
  };
}

// The subscription's first-party sign-in host, compared by full SHA-256 so the bundle does not name it.
const AUTHORIZATION_HOST_SHA256 = '62783ad1af29dbc15dd873196dc02d4f3f53265b7335535f043ad492fa2ee146';
const sha256Hex = async (value: string) =>
  [...new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(value)))].map(byte => byte.toString(16).padStart(2, '0')).join('');

export async function connectLocalModel(signal?: AbortSignal): Promise<string> {
  const data = await localRequest('connect', 'POST', signal);
  const url = new URL(data.authorizationUrl || '');
  if (url.protocol !== 'https:' || await sha256Hex(url.hostname) !== AUTHORIZATION_HOST_SHA256 ||
      (url.port && url.port !== '443') || url.username || url.password || url.hash) {
    throw new Error(ui('订阅授权地址无效。', 'The subscription authorization address is not valid.'));
  }
  return url.href;
}

export async function disconnectLocalModel(signal?: AbortSignal): Promise<boolean> {
  const result = await localRequest('disconnect', 'POST', signal);
  return result.revoked === true;
}

export async function cancelLocalModel(signal?: AbortSignal): Promise<void> {
  await localRequest('cancel', 'POST', signal);
}

export async function localClientStatus(signal?: AbortSignal): Promise<LocalModelStatus> {
  const data = await localRequest('local-client/status', 'GET', signal);
  return { available: data.available === true, connected: data.connected === true, installed: data.installed === true };
}

export async function setLocalClientConnection(connected: boolean, signal?: AbortSignal): Promise<void> {
  await localRequest(`local-client/${connected ? 'connect' : 'disconnect'}`, 'POST', signal);
}
