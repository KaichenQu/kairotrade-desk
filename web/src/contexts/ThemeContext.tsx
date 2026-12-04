import { createContext, useContext, useState, useEffect, ReactNode } from 'react';
import { KEYS, dropLegacy, readRaw, writeRaw } from '../lib/storage';

type Theme = 'light' | 'dark';
export type ThemePreference = Theme | 'system';

interface ThemeCtx {
  /** The theme on screen. */
  theme: Theme;
  /** What the user chose; 'system' follows the operating system live. */
  preference: ThemePreference;
  toggle: () => void;
  setTheme: (theme: ThemePreference) => void;
}

const Ctx = createContext<ThemeCtx>({ theme: 'light', preference: 'system', toggle: () => {}, setTheme: () => {} });
const THEME_COLOR: Record<Theme, string> = { dark: '#0d0d0f', light: '#f5f5f7' };
const DARK_QUERY = '(prefers-color-scheme: dark)';
const systemTheme = (): Theme => window.matchMedia?.(DARK_QUERY).matches ? 'dark' : 'light';

// A stored choice wins; without one (or with blocked storage) the theme follows the operating system.
// The legacy `ab-theme` is dropped unread: it was written on every visit, so returning users start on 'system'.
// web/public/theme-init.js repeats this rule before first paint; keep the two in step.
function initialPreference(): ThemePreference {
  try { dropLegacy(KEYS.theme); } catch { /* Blocked storage has nothing to migrate. */ }
  const stored = readRaw(KEYS.theme);
  return stored === 'dark' || stored === 'light' || stored === 'system' ? stored : 'system';
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [preference, setPreference] = useState<ThemePreference>(initialPreference);
  const [system, setSystem] = useState<Theme>(systemTheme);
  const theme = preference === 'system' ? system : preference;

  useEffect(() => {
    const media = window.matchMedia?.(DARK_QUERY);
    if (!media) return;
    const follow = () => setSystem(media.matches ? 'dark' : 'light');
    media.addEventListener('change', follow);
    return () => media.removeEventListener('change', follow);
  }, []);

  useEffect(() => {
    document.documentElement.setAttribute('data-theme', theme);
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', THEME_COLOR[theme]);
  }, [theme]);

  const setTheme = (next: ThemePreference) => {
    setPreference(next);
    writeRaw(KEYS.theme, next); // Blocked storage keeps the choice for this session only.
  };
  const toggle = () => setTheme(theme === 'dark' ? 'light' : 'dark');

  return <Ctx.Provider value={{ theme, preference, toggle, setTheme }}>{children}</Ctx.Provider>;
}

export const useTheme = () => useContext(Ctx);
