import { useEffect, useState } from 'react';
import { ui } from '../i18n';
import { StateLine } from './ui/StateLine';
import '../styles/screener.css';

interface ScreenerPaneProps {
  t: (k: string) => string;
  theme: 'light' | 'dark';
  lang: string;
}

// TradingView's embed loader (embed-widget-screener.js) only builds this iframe. Building it here keeps
// third-party script out of the app origin, whose local storage holds the Supabase session.
const SCREENER_ORIGIN = 'https://www.tradingview-widget.com';

function screenerSrc(theme: 'light' | 'dark', lang: string): string {
  // The settings the loader serialised for this config: locale goes in the query, the rest in the hash.
  const settings = {
    width: '100%',
    height: '100%',
    defaultColumn: 'overview',
    defaultScreen: 'most_capitalized',
    market: 'america',
    showToolbar: true,
    isTransparent: false,
    colorTheme: theme === 'dark' ? 'dark' : 'light',
    enableScrolling: true,
    utm_source: location.hostname,
    utm_medium: 'widget',
    utm_campaign: 'screener',
    'page-uri': location.href.replace(/^https?:(\/\/)?/, ''),
    // A ticker click opens this in a new tab (the widget allows no other target); {tvprosymbol} is EXCHANGE:SYMBOL,
    // which /desk?symbol= reads. The widget prefixes a non-http URL with http://, so the iOS app keeps TradingView's link.
    ...(location.protocol.startsWith('http') && { largeChartUrl: `${location.origin}/desk?symbol={tvprosymbol}` }),
  };
  const locale = lang === 'zh' ? 'zh_CN' : 'en';
  return `${SCREENER_ORIGIN}/embed-widget/screener/?locale=${locale}#${encodeURIComponent(JSON.stringify(settings))}`;
}

function ScreenerPane({ t, theme, lang }: ScreenerPaneProps) {
  const [attempt, setAttempt] = useState(0);
  const key = `${theme}-${lang}-${attempt}`;
  // State belongs to one frame and resets during render when the key changes. Route changes commit in a transition,
  // so mount effects can run after the frame's load; a reset there would undo that load and wait out the timer.
  const [frame, setFrame] = useState({ key, loaded: false, timedOut: false });
  if (frame.key !== key) setFrame({ key, loaded: false, timedOut: false });
  // A load after the timeout means the widget arrived late; loaded wins, so the overlay that covers it goes.
  const failed = frame.timedOut && !frame.loaded;
  const screenerLoading = !frame.loaded && !frame.timedOut;

  useEffect(() => {
    // A hung widget request never fires load; give up after 10 s.
    const timer = window.setTimeout(() => setFrame((current) => current.key === key ? { ...current, timedOut: true } : current), 10_000);
    return () => window.clearTimeout(timer);
  }, [key]);

  const onLoad = () => setFrame((current) => current.key === key ? { ...current, loaded: true } : current);

  return (
    <section className="screener-mount">
      <header>
        <strong>{t('scrScreener')}</strong>
      </header>
      <div className="scr-host">
        <div className="scr-tv-host">
          <iframe
            key={key}
            className="scr-tv-frame"
            src={screenerSrc(theme, lang)}
            title={ui('选股表', 'Screener')}
            onLoad={onLoad}
          />
        </div>
        {screenerLoading && <div className="scr-loading">{t('loading')}</div>}
        {failed && (
          <div className="scr-loading scr-failed">
            <StateLine kind="error" action={{ label: ui('重新加载', 'Reload'), onClick: () => setAttempt((value) => value + 1) }}>{ui('选股表无法加载', 'The screener failed to load')}</StateLine>
          </div>
        )}
      </div>
      <footer>
        <span>{ui('美股', 'US market')}</span>
        <span>{ui('中文', 'EN')}</span>
        <span className={screenerLoading || failed ? '' : 'ready'}>{screenerLoading ? t('loading') : failed ? ui('未加载', 'Not loaded') : ui('已加载', 'Loaded')}</span>
      </footer>
    </section>
  );
}

export default ScreenerPane;
