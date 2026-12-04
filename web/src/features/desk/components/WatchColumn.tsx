import { useEffect, useMemo, useState } from "react";
import { List } from "lucide-react";
import CompanyLogo from "../../../components/CompanyLogo";
import { loadFavsFromStorage, quoteSymbolFor, useWatchlistQuotes } from "../../../components/Watchlist";
import { useWatchPicks } from "../../markets/WatchPicks";
import { KEYS, physicalKey } from "../../../lib/storage";
import { tileExchange } from "../../../lib/sectors";
import { instrumentKey } from "../../../lib/instrumentKey";
import { linkedInstrument } from "../../../lib/symbolLookup";
import { ui } from "../../../i18n";

interface Props {
  activeKey: string;
  currentInterval: string;
  onSelect: (sym: string, exch: string, interval: string, source: HTMLButtonElement) => void;
  onOpenAll: () => void;
}

// The slim watchlist beside the chart from 1180px: favourites, then the daily picks (观察仓) not already among them;
// one click switches the chart as a drawer tile does. Futures live in the drawer and in the user's own favourites.
// Favourites are the drawer's stored list; the drawer's remote sync rewrites that list and announces it, so the column follows.
export default function WatchColumn({ activeKey, currentInterval, onSelect, onOpenAll }: Props) {
  const storageKey = physicalKey(KEYS.watchlistFavs);
  const [favs, setFavs] = useState(() => [...loadFavsFromStorage(storageKey)]);
  useEffect(() => {
    const reload = (event: Event) => {
      if (!(event instanceof CustomEvent) || event.detail === storageKey) setFavs([...loadFavsFromStorage(storageKey)]);
    };
    window.addEventListener("kairo-watchlist-change", reload);
    return () => window.removeEventListener("kairo-watchlist-change", reload);
  }, [storageKey]);
  const stocks = useMemo(() => favs.flatMap(key => {
    const [e, s] = key.split(":");
    return e && s ? [{ s, e, q: quoteSymbolFor(s, e) ?? s }] : [];
  }), [favs]);
  const { list, picks } = useWatchPicks(true);
  const watched = useMemo(() => {
    const listed = new Set(stocks.map(stock => stock.s));
    return [...new Set(picks.map(pick => pick.symbol))].flatMap(symbol => {
      const instrument = listed.has(symbol) ? null : linkedInstrument(symbol);
      return instrument ? [instrument] : [];
    });
  }, [picks, stocks]);
  const symbols = useMemo(() => [...new Set([...stocks.map(stock => stock.q), ...watched.map(item => item.symbol)])], [stocks, watched]);
  const [activeExchange, activeSymbol = ""] = activeKey.split(":");
  const { quoteLine } = useWatchlistQuotes(symbols, quoteSymbolFor(activeSymbol, activeExchange));

  const row = (key: string, label: string, quoteSymbol: string, select: (source: HTMLButtonElement) => void) => {
    const line = quoteLine(quoteSymbol);
    // A click opens the canonical spelling (NASDAQ:DELL opens NYSE:DELL), so both sides compare canonically.
    const active = instrumentKey(activeKey) === instrumentKey(key);
    const name = line.spoken ? ui(`${label}，${line.spoken}`, `${label}, ${line.spoken}`) : label;
    return (
      <li key={key}>
        <button type="button" data-mk-spot className={`desk-watch-row${active ? " active" : ""}`} aria-pressed={active} aria-label={name}
          title={line.status || undefined} onClick={event => select(event.currentTarget)}>
          <CompanyLogo symbol={label} />
          <span className="desk-watch-sym">{label}</span>
          <span className={`desk-watch-price${line.stale ? " is-stale" : ""}`}>{line.price}</span>
          <span className={`desk-watch-change${line.direction}`}>{line.change ?? ""}</span>
        </button>
      </li>
    );
  };
  // Narrow only once the picks have answered, so a user without favourites does not see the column grow back on load.
  const empty = list !== null && !stocks.length && !watched.length;

  return (
    <aside className={`desk-watch${empty ? " is-empty" : ""}`} data-mk="spotlight" aria-label={ui("自选列表", "Watchlist")}>
      <div className="desk-watch-head">
        <button type="button" className="desk-watch-all" aria-label={ui("自选列表", "Watchlist")} title={ui("自选列表", "Watchlist")} onClick={onOpenAll}>
          <List size={16} aria-hidden="true" />
        </button>
      </div>
      {stocks.length > 0 && (
        <section aria-labelledby="desk-watch-favs">
          <h3 id="desk-watch-favs" className="desk-watch-label">{ui("自选", "Favorites")}</h3>
          <ul>
            {stocks.map(stock => row(`${stock.e}:${stock.s}`, stock.s, stock.q,
              source => onSelect(stock.s, tileExchange(stock.s, stock.e) ?? stock.e, currentInterval, source)))}
          </ul>
        </section>
      )}
      {watched.length > 0 && (
        <section aria-labelledby="desk-watch-picks">
          <h3 id="desk-watch-picks" className="desk-watch-label">{ui("观察仓", "Watch positions")}</h3>
          <ul>
            {watched.map(item => row(`${item.exchange}:${item.symbol}`, item.symbol, item.symbol,
              source => onSelect(item.symbol, item.exchange, currentInterval, source)))}
          </ul>
        </section>
      )}
    </aside>
  );
}
