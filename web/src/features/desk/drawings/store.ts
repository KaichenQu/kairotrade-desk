import { useEffect, useMemo, useState, useSyncExternalStore } from "react";
import { KEYS, ownerSuffixes, physicalKey, readJSON, readRaw, removeRaw, writeJSON } from "../../../lib/storage";
import { aliasesOf, instrumentKey } from "../../../lib/instrumentKey";
import { parseDrawings, type Drawing } from "./model";

const keyOf = (name: string) => physicalKey(KEYS.chartDrawings, name);

// An alias key whose lines are on screen; `rest` is what in it did not parse, kept there when the alias is settled.
interface Carried { key: string; rest: unknown[] }
interface Loaded {
  key: string;
  drawings: Drawing[];
  carried: Carried[];
  // The canonical value is absent or parsed whole, so a merge may store over it; an unreadable one is never overwritten.
  mergeable: boolean;
}

// The instrument's lines with those saved under its other spellings merged in, read only. On an id in both, the
// canonical key's geometry wins: a drawing carries no edit time.
function load(name: string): Loaded {
  const key = keyOf(name);
  const raw = readJSON(KEYS.chartDrawings, null, key);
  const drawings = parseDrawings(raw);
  const mergeable = readRaw(KEYS.chartDrawings, key) === null || (Array.isArray(raw) && drawings.length === raw.length);
  const seen = new Set(drawings.map(item => item.id)), carried: Carried[] = [];
  for (const alias of aliasesOf(name, ownerSuffixes(KEYS.chartDrawings)).map(keyOf)) {
    const items = readJSON(KEYS.chartDrawings, null, alias);
    if (!Array.isArray(items)) continue;
    const rest = items.filter(item => !parseDrawings([item]).length);
    for (const item of parseDrawings(items)) if (!seen.has(item.id)) { seen.add(item.id); drawings.push(item); }
    carried.push({ key: alias, rest });
  }
  return { key, drawings, carried, mergeable };
}

// After the canonical key holds the carried lines: each alias keeps only what did not parse, or goes.
function settle(carried: Carried[]) {
  for (const { key, rest } of carried) {
    if (rest.length) writeJSON(KEYS.chartDrawings, rest, key);
    else removeRaw(KEYS.chartDrawings, key);
  }
}

// Stores a merge that `load` found, when the canonical value may be written over.
function commit(loaded: Loaded): Loaded {
  if (!loaded.carried.length || !loaded.mergeable || !writeJSON(KEYS.chartDrawings, loaded.drawings, loaded.key)) return loaded;
  settle(loaded.carried);
  return { ...loaded, carried: [] };
}

// Whether the last save failed (storage full or blocked); the next save that lands clears it, and so does an owner
// change. It outlives an instrument switch on purpose: the lines left unsaved there are still lost on a reload.
let saveFailed = false;
const listeners = new Set<() => void>();
function setSaveFailed(next: boolean) {
  if (next === saveFailed) return;
  saveFailed = next;
  for (const listener of listeners) listener();
}
if (typeof window !== "undefined") window.addEventListener("kairo-private-owner-change", () => setSaveFailed(false));
export const useDrawingSaveFailed = () => useSyncExternalStore(listener => {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}, () => saveFailed);

// Drawings of one instrument (`<exchange>:<symbol>`) under the current owner's key, saved on every change.
// State is keyed by the physical key, so a save only ever writes the key whose list is on screen.
export function useDrawings(instrument: string): [Drawing[], (next: Drawing[]) => void] {
  const name = instrumentKey(instrument), key = keyOf(name);
  const [state, setState] = useState(() => load(name));
  // Rendering only reads, once per switch: a switched instrument shows its lines at once, and the effect below stores any merge.
  const switched = useMemo(() => (state.key === key ? null : load(name)), [state.key, key, name]);
  const current = switched ?? state;
  // Also re-read when another tab or the installed app saves this key, or the owner changes, so the next save here
  // builds on that list instead of overwriting it with the one read at mount.
  useEffect(() => {
    const refresh = () => setState(commit(load(name)));
    refresh();
    // A storage event for this instrument under any spelling (`<base>:<exchange>:<symbol>:<owner>`), or a cleared storage.
    // The owner is read per event: a sign-out or account switch moves it without remounting the desk.
    const base = `${KEYS.chartDrawings.base}:`;
    const reread = (event: Event) => {
      const owner = keyOf(name).slice(keyOf(name).lastIndexOf(":"));
      if (event instanceof StorageEvent && event.key !== null
        && !(event.key.startsWith(base) && event.key.endsWith(owner) && instrumentKey(event.key.slice(base.length, -owner.length)) === name)) return;
      refresh();
    };
    window.addEventListener("storage", reread);
    window.addEventListener("kairo-private-owner-change", reread);
    return () => {
      window.removeEventListener("storage", reread);
      window.removeEventListener("kairo-private-owner-change", reread);
    };
  }, [name]);
  const save = (drawings: Drawing[]) => {
    const { key, carried } = current;
    // A failed write keeps the drawings on screen for this session and says so on the toolbar.
    const saved = drawings.length ? writeJSON(KEYS.chartDrawings, drawings, key) : (removeRaw(KEYS.chartDrawings, key), true);
    // The first write that lands settles the aliases, so a line deleted here cannot come back from one.
    if (saved) settle(carried);
    setState({ key, drawings, carried: saved ? [] : carried, mergeable: true });
    setSaveFailed(!saved);
  };
  return [current.drawings, save];
}
