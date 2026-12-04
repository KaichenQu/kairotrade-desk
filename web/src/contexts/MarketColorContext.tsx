import { createContext, useCallback, useContext, useLayoutEffect, useState, type ReactNode } from 'react';
import { getLang } from '../i18n';
import { KEYS, readRaw, writeRaw } from '../lib/storage';

export type MarketColors = 'us' | 'cn';
const Context = createContext<{ marketColors: MarketColors; setMarketColors: (value: MarketColors) => void }>({ marketColors: 'us', setMarketColors() {} });

// A saved choice wins; otherwise the Chinese UI defaults to red-up and English to green-up.
// The default is not written back, so it keeps following the language until the user picks.
function initialColors(): MarketColors {
  const stored = readRaw(KEYS.marketColors); // Blocked storage falls back to the language default.
  if (stored === 'us' || stored === 'cn') return stored;
  return getLang() === 'zh' ? 'cn' : 'us';
}

export function MarketColorProvider({ children }: { children: ReactNode }) {
  const [marketColors, setColors] = useState<MarketColors>(initialColors);
  useLayoutEffect(() => {
    document.documentElement.dataset.marketColors = marketColors;
  }, [marketColors]);
  const setMarketColors = useCallback((value: MarketColors) => {
    setColors(value);
    writeRaw(KEYS.marketColors, value); // Blocked storage keeps the current session preference.
  }, []);
  return <Context.Provider value={{ marketColors, setMarketColors }}>{children}</Context.Provider>;
}

export const useMarketColors = () => useContext(Context);
