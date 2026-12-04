import { supabase } from './supabase'
import { accountAccess } from './accountAccess'
import { KEYS, physicalKey } from './storage'

export async function loadUserWatchlist(): Promise<{ favorites: Set<string>; error?: boolean }> {
  if (!supabase || !accountAccess().authenticated) return { favorites: new Set() }
  try {
    const { data, error } = await supabase.from('watchlist').select('symbol,exchange')
    if (error) return { favorites: new Set(), error: true }
    if (!data) return { favorites: new Set() }
    return { favorites: new Set(data.map((r: { symbol: string; exchange: string }) => `${r.exchange}:${r.symbol}`)) }
  } catch {
    return { favorites: new Set(), error: true }
  }
}

export async function syncWatchlistItem(exchange: string, symbol: string, action: 'add' | 'remove', storageKey: string): Promise<void> {
  if (!supabase || !accountAccess().authenticated || physicalKey(KEYS.watchlistFavs) !== storageKey) return
  const { data: { user } } = await supabase.auth.getUser()
  if (!user || !accountAccess().authenticated ||
      storageKey !== `${KEYS.watchlistFavs.base}:user-${encodeURIComponent(user.id)}` ||
      physicalKey(KEYS.watchlistFavs) !== storageKey) return
  const { error } = action === 'add'
    ? await supabase.from('watchlist').upsert(
        { user_id: user.id, symbol, exchange },
        { onConflict: 'user_id,symbol,exchange' }
      )
    : await supabase.from('watchlist').delete()
        .eq('user_id', user.id).eq('symbol', symbol).eq('exchange', exchange)
  if (error) throw error
}

export async function loadUserSettings(userId: string): Promise<{ use_trade_notes: boolean; error?: boolean }> {
  if (!supabase) return { use_trade_notes: false }
  try {
    const { data, error } = await supabase.from('user_settings').select('*').eq('user_id', userId).maybeSingle()
    if (error) return { use_trade_notes: false, error: true }
    return data ?? { use_trade_notes: false }
  } catch {
    return { use_trade_notes: false, error: true }
  }
}

export async function updateUserSettings(userId: string, updates: Record<string, unknown>): Promise<void> {
  if (!supabase) return
  const { error } = await supabase.from('user_settings').upsert(
    { user_id: userId, updated_at: new Date().toISOString(), ...updates },
    { onConflict: 'user_id' }
  )
  if (error) throw error
}
