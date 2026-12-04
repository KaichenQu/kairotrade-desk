import { useEffect, useState } from 'react';
import { useAccountAccess } from './accountAccess';
import { loadUserWatchlist } from './supabaseHelpers';
import { researchSymbol } from './questionSymbols';
import { KEYS, physicalKey, readJSON } from './storage';

function readFavorites(key: string): string[] {
  const value = readJSON(KEYS.watchlistFavs, [], key);
  return Array.isArray(value) ? value.map(researchSymbol).filter(Boolean) : [];
}

export function useResearchInterests() {
  const { authenticated } = useAccountAccess();
  const key = physicalKey(KEYS.watchlistFavs);
  const [favorites, setFavorites] = useState(() => ({ key, symbols: readFavorites(key) }));
  useEffect(() => {
    let active = true;
    let revised = false;
    const refresh = () => {
      revised = true;
      setFavorites({ key, symbols: readFavorites(key) });
    };
    const changed = (event: Event) => {
      if ((event as CustomEvent<string>).detail === key) refresh();
    };
    const stored = (event: StorageEvent) => {
      if (event.key === key || event.key === null) refresh();
    };
    setFavorites({ key, symbols: readFavorites(key) });
    window.addEventListener('kairo-watchlist-change', changed);
    window.addEventListener('storage', stored);
    if (authenticated) {
      void loadUserWatchlist().then(result => {
        if (!active || revised || result.error || physicalKey(KEYS.watchlistFavs) !== key) return;
        setFavorites({ key, symbols: [...result.favorites].map(researchSymbol).filter(Boolean) });
      });
    }
    return () => {
      active = false;
      window.removeEventListener('kairo-watchlist-change', changed);
      window.removeEventListener('storage', stored);
    };
  }, [key, authenticated]);

  return { favorites: favorites.key === key ? favorites.symbols : readFavorites(key) };
}
