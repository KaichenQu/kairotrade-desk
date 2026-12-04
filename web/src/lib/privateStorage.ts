const OWNER_KEY = 'kairo-private-owner';
let owner = 'preview';
try { owner = sessionStorage.getItem(OWNER_KEY) || owner; } catch { /* Use memory when storage is unavailable. */ }

export function privateStorageKey(base: string): string {
  return `${base}:${owner}`;
}

export function clearSessionSecrets(): void {
  try {
    for (let index = sessionStorage.length - 1; index >= 0; index--) {
      const key = sessionStorage.key(index);
      if (key?.startsWith('ab-llm-custom')) sessionStorage.removeItem(key);
    }
    localStorage.removeItem('ab-llm-custom');
  } catch { /* Storage restrictions must not prevent sign-out. */ }
}

export function setPrivateStorageOwner(userId: string | null, preview = false): string {
  const next = userId ? `user-${encodeURIComponent(userId)}` : preview ? 'preview' : 'signed-out';
  const changed = next !== owner;
  if (changed) clearSessionSecrets();
  owner = next;
  try { sessionStorage.setItem(OWNER_KEY, owner); } catch { /* The in-memory scope remains isolated. */ }
  if (changed && typeof window !== 'undefined') window.dispatchEvent(new Event('kairo-private-owner-change'));
  return owner;
}
