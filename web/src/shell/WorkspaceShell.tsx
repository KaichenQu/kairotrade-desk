import { lazy, Suspense, useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { Link, NavLink, useLocation, useNavigate, useNavigationType } from 'react-router-dom';
import {
  ArrowUpRight,
  ChevronDown,
  CircleHelp,
  Ellipsis,
  Moon,
  PanelLeft,
  PanelLeftClose,
  Plus,
  Search,
  Settings,
  Sun,
  User,
  X,
} from 'lucide-react';
import type { Section as SettingsSection } from '../components/SettingsModal';
import type { ThemePreference } from '../contexts/ThemeContext';
import CreditsBadge from '../components/CreditsBadge';
import TickerTape from '../components/TickerTape';
import { Dialog } from '../components/ui/Dialog';
import { OverlayPresence } from '../components/ui/OverlayPresence';
import { StateLine } from '../components/ui/StateLine';
import { buttonVariants } from '../components/ui/button';
import { useMagnetic } from '../lib/useMagnetic';
import { SHORT_WINDOW, useMediaQuery } from '../lib/useMediaQuery';
import { useAccountAccess } from '../lib/accountAccess';
import { ui, type Lang } from '../i18n';
import BrandMark from '../components/BrandMark';
import CompanyLogo from '../components/CompanyLogo';
import { COMPANY_LOGOS } from '../lib/companyLogos';
import { lookupSymbol } from '../lib/symbolLookup';
import { holdScroll, scrollMemory, USER_INPUT } from '../lib/scrollMemory';
import { KEYS, readRaw, writeRaw } from '../lib/storage';
import { ROUTES, navRoutes, routeFor } from '../routes';

const SettingsModal = lazy(() => import('../components/SettingsModal'));

// The sidebar, the tab bar, the 更多 sheet, the command palette and the title all derive from the route table.
const NAVIGATION = navRoutes('main');
const MORE = navRoutes('more');
const CONNECTIONS = navRoutes('bottom')[0];
// The tab bar's short labels where the sidebar's would not fit a fifth of a phone.
const TAB_LABEL: Record<string, () => string> = { '/desk': () => ui('交易台', 'Desk'), '/watch': () => ui('观察', 'Watch') };
// A section stays current on its subpaths (/strategies/scan, /strategies/<slug>).
const inSection = (path: string, pathname: string) => (path === '/' ? pathname === '/' : pathname === path || pathname.startsWith(`${path}/`));
const PALETTE = ROUTES.filter(route => route.nav || route.palette);
const MAC = /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent);
// From this width a sidebar; below it the bottom tab bar, whose 更多 opens the sidebar's content as a sheet. A wide, short
// window (a half-screen laptop, browser zoom) keeps the rail too: a floating tab bar there costs the chart a tenth of its height.
// The same media list gates the sidebar CSS (workspace.css) and --tabbar-clearance (tokens.css).
const DESKTOP_SIDEBAR = `(min-width: 1024px), ${SHORT_WINDOW}`;
// Without a stored choice the sidebar is expanded from this width and a rail below it.
const WIDE_SIDEBAR = '(min-width: 1280px)';
// Class form of the WP1 Button: the menu and search buttons need refs, which Button (no forwardRef) cannot take.
const ICON_BUTTON = buttonVariants({ variant: 'ghost', size: 'icon' });

// The desk's own drawing (a monitor with candles), used wherever 交易台 is a navigation item; sized like a lucide icon.
function DeskGlyph({ size = 20 }: { size?: number; strokeWidth?: number }) {
  return (
    <svg viewBox="0 0 28 28" width={size} height={size} fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="3" y="4" width="22" height="15" rx="2.5" />
      <path d="M14 19v4M9.5 23.5h9" />
      <path d="M9 10v6M14 8v8M19 6v10" />
      <rect x="7.5" y="12" width="3" height="2.5" rx=".6" />
      <rect x="12.5" y="10" width="3" height="4" rx=".6" />
      <rect x="17.5" y="8" width="3" height="5.5" rx=".6" fill="currentColor" />
    </svg>
  );
}

interface SymbolHit {
  symbol: string;
  /** `/desk?symbol=` target: `EX:SYM`, or the bare symbol for a US stock. */
  link: string;
  /** In the logo set, a favourite or a desk future; a merely ticker-shaped query is not. */
  known: boolean;
}

function symbolHit(query: string): SymbolHit | null {
  const found = lookupSymbol(query);
  if (!found) return null;
  const { symbol, exchange, listed } = found;
  return { symbol, link: `/desk?symbol=${encodeURIComponent(exchange ? `${exchange}:${symbol}` : symbol)}`, known: COMPANY_LOGOS.has(symbol) || listed };
}

interface Props {
  children: ReactNode;
  theme: string;
  lang: Lang;
  onLanguageChange: (lang: Lang) => void;
  onThemeChange: (theme: ThemePreference) => void;
  onThemeToggle: () => void;
  userEmail?: string;
  onSignIn?: () => void;
  onSignOut?: () => void;
  notices?: string[];
  /** Transient message: an overlay under the header, so showing or hiding it never moves the page. */
  toast?: string;
}

export default function WorkspaceShell({
  children,
  theme,
  lang,
  onLanguageChange,
  onThemeChange,
  onThemeToggle,
  userEmail,
  onSignIn,
  onSignOut,
  notices = [],
  toast,
}: Props) {
  const lastToast = useRef(toast);
  if (toast) lastToast.current = toast;
  const { preview } = useAccountAccess();
  const location = useLocation();
  const navigate = useNavigate();
  const desktop = useMediaQuery(DESKTOP_SIDEBAR);
  const wide = useMediaQuery(WIDE_SIDEBAR);
  const [mobileOpen, setMobileOpen] = useState(false);
  // A stored choice wins; without one the sidebar follows the width (expanded from 1280, a rail below).
  const [railExpanded, setRailExpanded] = useState(() => {
    const stored = readRaw(KEYS.sidebar);
    return stored ? stored === 'expanded' : matchMedia(WIDE_SIDEBAR).matches;
  });
  useEffect(() => {
    if (!readRaw(KEYS.sidebar)) setRailExpanded(wide);
  }, [wide]);
  // Expanded under 1280 the sidebar floats over the page instead of pushing it; Esc, an outside press or a pick collapse it.
  const floating = desktop && !wide && railExpanded;
  const railToggleRef = useRef<HTMLButtonElement>(null);
  // The toggle sits in the brand row when expanded and at the rail's foot when collapsed, so it takes the focus along.
  const refocusToggle = useRef(false);
  useLayoutEffect(() => {
    if (refocusToggle.current) railToggleRef.current?.focus();
    refocusToggle.current = false;
  }, [railExpanded]);
  const toggleRail = () => {
    writeRaw(KEYS.sidebar, railExpanded ? 'collapsed' : 'expanded');
    refocusToggle.current = document.activeElement === railToggleRef.current;
    setRailExpanded(!railExpanded);
  };
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsSection, setSettingsSection] = useState<SettingsSection>('appearance');
  const [searchOpen, setSearchOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [activeResult, setActiveResult] = useState(0);
  const newResearchRef = useRef<HTMLButtonElement>(null);
  useMagnetic(newResearchRef, desktop);
  const menuRef = useRef<HTMLButtonElement>(null);
  const drawerSearchRef = useRef<HTMLButtonElement>(null);
  const searchButtonRef = useRef<HTMLButtonElement>(null);
  const sidebarRef = useRef<HTMLElement>(null);
  const bodyRef = useRef<HTMLDivElement>(null);
  const headerRef = useRef<HTMLElement>(null);
  const wasMenuOpen = useRef(false);
  const current = routeFor(location.pathname) ?? ROUTES[0];
  const title = current.title();
  // The pages that lead with quotes carry the tape as a second header row at every width.
  const tape = current.path === '/' || current.path === '/research';
  const drawerOpen = mobileOpen && !desktop;
  const titleSlotRef = useRef<HTMLSpanElement>(null);
  const [titleFits, setTitleFits] = useState(true);

  // Re-measured when the slot resizes and when the title changes (route or language).
  useLayoutEffect(() => {
    const slot = titleSlotRef.current;
    if (!slot) return;
    const measure = () => {
      const text = (slot.firstElementChild as HTMLElement).scrollWidth;
      // A `display: contents` slot (bars 1000 px and wider) has no box of its own and always has the room.
      setTitleFits(getComputedStyle(slot).display === 'contents' || text <= slot.clientWidth);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(slot);
    return () => observer.disconnect();
  }, [title]);

  useLayoutEffect(() => {
    const header = headerRef.current;
    if (!header) return;
    const updateHeight = () => header.parentElement?.style.setProperty('--header-h', `${header.getBoundingClientRect().height}px`);
    updateHeight();
    const observer = new ResizeObserver(updateHeight);
    observer.observe(header);
    return () => observer.disconnect();
  }, []);

  // The content frame, not the window, scrolls, so the router cannot restore it: offsets are kept per history entry.
  const navigationType = useNavigationType();
  const contentRef = useRef<HTMLDivElement>(null);
  const [memory] = useState(() => scrollMemory({ key: location.key, path: location.pathname, hash: location.hash }));
  useEffect(() => {
    const content = contentRef.current;
    if (!content) return;
    const save = () => memory.save(content.scrollTop);
    content.addEventListener('scroll', save, { passive: true });
    return () => content.removeEventListener('scroll', save);
  }, []);
  useLayoutEffect(() => {
    const content = contentRef.current;
    if (!content) return;
    const top = memory.enter(navigationType, { key: location.key, path: location.pathname, hash: location.hash }, content.scrollTop);
    if (top !== null) return holdScroll(content, top, undefined, undefined, undefined, memory.hold(top));
  }, [location.key]);
  const dropOwed = useRef(() => {});
  useLayoutEffect(() => dropOwed.current(), [location.key]);

  // Chromium's own scroll anchoring keeps the view when content above it changes height, but only in part when the frame
  // itself changes width (a fold, an unfold, a rotation, the rail): then the element at the top of the view, or its nearest
  // ancestor that survives a layout swap, is put back. The anchor is read when a scroll ends (a timer stands in for
  // scrollend where the engine lacks it, as older Safari and WKWebView do) and at most once a frame after the page's height
  // changes, never per scroll frame. A width change while a scroll is still moving (a touch fling) writes nothing then: the
  // shift it caused is added once the scroll ends, so the fling is not stopped. Anchors read in a one-column layout and a
  // two-column one do not compose, so a trip through widths would not come back: until the user scrolls, taps or types
  // in the page, going back to a width the view has left returns to the scrollTop it left at.
  useEffect(() => {
    const content = contentRef.current;
    if (!content) return;
    let chain: { el: Element; top: number }[] = [];
    let width = content.clientWidth;
    let lastScroll = -Infinity, streak = 0, owed = 0, frame = 0, timer = 0, settle = 0, expire = 0, top = content.scrollTop, span = 0;
    // The scrollTop at each width the view has left; `top` is the last one seen before a layout could clamp or anchor it.
    // `want` is the one being returned to while the page, which re-renders over a few frames, is still too short for it.
    // The re-render after a width change measured at most 27ms (two height changes), so a return still short after 250ms
    // is a page that got shorter: it is dropped, and later height changes (a section opened, rows loading) move nothing.
    const left = new Map<number, number>();
    let want: number | undefined;
    // Input in the page (a tap that opens a section, typing) changes what a remembered scrollTop shows.
    const forget = () => { left.clear(); want = undefined; };
    // A top in the content's own coordinates (view top plus scrollTop): a scroll moves nothing, only a layout change does.
    const at = (el: Element) => el.getBoundingClientRect().top - edge() + content.scrollTop;
    // The scroll event a correction causes is the shell's own, not the user's: it does not count toward a fling.
    const write = (by: number) => { content.scrollTop += by; top = content.scrollTop; };
    const edge = () => headerRef.current?.getBoundingClientRect().bottom ?? content.getBoundingClientRect().top;
    const pick = () => {
      cancelAnimationFrame(frame);
      frame = 0;
      // A width change the observer has not handled yet: the anchor read before it is the one that change needs.
      if (content.clientWidth !== width) return;
      const rect = content.getBoundingClientRect();
      let el = document.elementsFromPoint(rect.left + rect.width / 2, edge() + 1).find(node => node !== content && content.contains(node) && !headerRef.current?.contains(node)) ?? null;
      chain = [];
      for (; el && el !== content; el = el.parentElement) {
        // An element inside a nested scroller (the home news list) moves when that scroller scrolls, which no event here
        // reports: the chain starts at the outermost one, whose box only a layout change moves.
        if (el.scrollHeight > el.clientHeight && /auto|scroll/.test(getComputedStyle(el).overflowY)) chain = [];
        // A link with no box (display: contents) reads a zero rect, the view's top, and would put its start there later.
        if (el.getClientRects().length) chain.push({ el, top: at(el) });
      }
    };
    // Three or more scroll events a frame or two apart (under 50ms), the last within 100ms: a scroll that is still moving.
    // One or two events are jumps (Chromium's own anchoring, a programmatic scroll) and do not hold the correction back.
    const moving = () => performance.now() - lastScroll < 100 && streak >= 2;
    const ended = () => {
      clearTimeout(settle);
      if (owed) { write(owed); owed = 0; }
      pick();
    };
    // An owed shift lands at scrollend, or once no scroll has moved for 100ms (an engine or a fling that never says so).
    const later = () => { clearTimeout(settle); settle = window.setTimeout(() => (moving() ? later() : ended()), 100); };
    const native = 'onscrollend' in window;
    // Not the user's: a correction, or the browser clamping or anchoring scrollTop in a layout. Its scroll event lands
    // after the observer recorded the result in `top` (once or twice), or, when a script forced that layout, before the
    // observer ran: then the width or the scroll range (`span`) is not the one recorded yet, as in holdScroll.
    const onScroll = () => {
      if (content.scrollTop === top) return;
      if (content.clientWidth === width && content.scrollHeight - content.clientHeight === span) { forget(); top = content.scrollTop; }
      const now = performance.now();
      streak = now - lastScroll < 50 ? streak + 1 : 0;
      lastScroll = now;
      if (!native) { clearTimeout(timer); timer = window.setTimeout(ended, 150); }
    };
    const observer = new ResizeObserver(() => {
      if (content.clientWidth === width) {
        if (want !== undefined) write(want - content.scrollTop);
        top = content.scrollTop;
        span = content.scrollHeight - content.clientHeight;
        if (Math.abs(top - (want ?? top)) < 1) want = undefined;
        frame ||= requestAnimationFrame(pick);
        return;
      }
      // A return not reached yet: `top` is the clamped value, the target is still the position at that width.
      left.set(width, want ?? top);
      want = left.get(content.clientWidth);
      clearTimeout(expire);
      if (want !== undefined) expire = window.setTimeout(() => { want = undefined; }, 250);
      width = content.clientWidth;
      const kept = chain.find(link => link.el.isConnected && link.el.getClientRects().length);
      // From `top` when the scroll is still: Chromium may already have anchored part of this layout change itself. A moving
      // scroll's last steps have not reached `top` yet (their events come later), so it counts from the current scrollTop.
      const from = moving() ? content.scrollTop : top;
      const shift = want !== undefined ? want - content.scrollTop : kept ? from + at(kept.el) - kept.top - content.scrollTop : 0;
      if ((content.scrollTop || want !== undefined) && shift) {
        if (moving()) { owed += shift; later(); }
        else write(shift);
      }
      top = content.scrollTop;
      span = content.scrollHeight - content.clientHeight;
      if (Math.abs(top - (want ?? top)) < 1) want = undefined;
      pick();
    });
    // The frame for its width, its children for the page's height (a card that finishes loading above the view).
    const watch = () => { observer.disconnect(); observer.observe(content); for (const child of content.children) observer.observe(child); };
    const children = new MutationObserver(watch);
    watch();
    children.observe(content, { childList: true });
    // A correction still owed when the route changes belongs to the page that is gone.
    dropOwed.current = () => { owed = 0; clearTimeout(settle); forget(); };
    content.addEventListener('scroll', onScroll, { passive: true });
    for (const type of USER_INPUT) content.addEventListener(type, forget, { passive: true });
    if (native) content.addEventListener('scrollend', ended);
    return () => {
      content.removeEventListener('scroll', onScroll);
      content.removeEventListener('scrollend', ended);
      for (const type of USER_INPUT) content.removeEventListener(type, forget);
      observer.disconnect();
      children.disconnect();
      cancelAnimationFrame(frame);
      clearTimeout(timer);
      clearTimeout(settle);
      clearTimeout(expire);
    };
  }, []);

  useEffect(() => {
    setMobileOpen(false);
  }, [location.pathname, desktop]);
  useEffect(() => {
    document.title = `${title} · KairoTrade`;
  }, [title]);
  useEffect(() => {
    const open = (event: Event) => {
      setSettingsSection((event as CustomEvent<{ section?: SettingsSection }>).detail?.section ?? 'appearance');
      setSettingsOpen(true);
    };
    window.addEventListener('kairo:open-settings', open);
    return () => window.removeEventListener('kairo:open-settings', open);
  }, []);
  // The palette Dialog returns focus to whatever was focused when it opened, so focus the search button first.
  const openSearch = () => {
    (drawerOpen ? drawerSearchRef : searchButtonRef).current?.focus();
    setActiveResult(0);
    setSearchOpen(true);
  };
  useEffect(() => {
    const handleKey = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        if (document.querySelector('dialog[open]:not(.workspace-command)')) return;
        event.preventDefault();
        if (searchOpen) setSearchOpen(false);
        else openSearch();
        return;
      }
      // Dialogs close themselves through their native cancel event; Esc closes only the topmost layer.
      if (event.key !== 'Escape' || event.defaultPrevented || document.querySelector('dialog[open]')) return;
      if (drawerOpen) {
        setMobileOpen(false);
        menuRef.current?.focus();
      } else if (floating) {
        refocusToggle.current = true;
        setRailExpanded(false);
      }
    };
    document.addEventListener('keydown', handleKey);
    return () => document.removeEventListener('keydown', handleKey);
  }, [drawerOpen, searchOpen, floating]);
  useEffect(() => {
    if (!floating) return;
    const away = (event: PointerEvent) => {
      if (!sidebarRef.current?.contains(event.target as Node)) setRailExpanded(false);
    };
    document.addEventListener('pointerdown', away);
    return () => document.removeEventListener('pointerdown', away);
  }, [floating]);
  useEffect(() => {
    if (!searchOpen) setQuery('');
  }, [searchOpen]);
  const needle = query.trim().toLowerCase();
  const pages = PALETTE.filter(({ title }) => title('zh').includes(needle) || title('en').toLowerCase().includes(needle));
  const hit = needle ? symbolHit(query) : null;
  // Searches on the desk replace each other instead of stacking entries; this is also Link's rule for a target equal to the current URL.
  // Read from the URL: `location` lags while a Back or Forward is still in its transition, and a push then would stack a second desk entry.
  const onDesk = window.location.pathname === '/desk';
  const results: Array<(typeof PALETTE)[number] | SymbolHit> = !hit ? pages : hit.known ? [hit, ...pages] : [...pages, hit];
  const optionId = (index: number) => `workspace-command-option-${index}`;
  useLayoutEffect(() => {
    if (sidebarRef.current) sidebarRef.current.inert = !desktop && !drawerOpen;
  }, [drawerOpen, desktop]);
  useEffect(() => {
    if (bodyRef.current) bodyRef.current.inert = drawerOpen;
    if (drawerOpen) sidebarRef.current?.querySelector<HTMLElement>('a')?.focus();
    else if (wasMenuOpen.current) menuRef.current?.focus();
    wasMenuOpen.current = drawerOpen;
    return () => {
      if (bodyRef.current) bodyRef.current.inert = false;
    };
  }, [drawerOpen]);

  const openAccount = () => {
    setSettingsSection('account');
    setSettingsOpen(true);
  };
  const openSettings = () => {
    setSettingsSection('appearance');
    setSettingsOpen(true);
  };

  const newResearch = () => {
    // Read the URL, not the rendered location: while a lazy route loads inside the router's transition, `location` still shows the previous page.
    if (window.location.pathname !== '/research' || window.location.search) navigate('/research', { state: { newResearch: true } });
    else window.dispatchEvent(new Event('kairo:new-research'));
    setMobileOpen(false);
  };

  const navLink = ({ path, title, icon, nav }: (typeof ROUTES)[number]) => {
    const Icon = path === '/desk' ? DeskGlyph : icon;
    return (
      <NavLink
        key={path}
        to={path}
        end={path === '/'}
        title={title()}
        aria-label={title()}
        className={({ isActive }) => `workspace-nav-link motion-press${isActive ? ' active' : ''}`}
      >
        <Icon size={20} strokeWidth={1.7} aria-hidden="true" />
        <span>{nav!.label?.() ?? title()}</span>
        {nav!.badge && <small>{nav!.badge()}</small>}
      </NavLink>
    );
  };
  const railToggle = desktop && (
    <button
      ref={railToggleRef}
      className={`${ICON_BUTTON} workspace-rail-toggle`}
      onClick={toggleRail}
      aria-expanded={railExpanded}
      aria-controls="workspace-drawer"
      aria-label={railExpanded ? ui('收起侧栏', 'Collapse sidebar') : ui('展开侧栏', 'Expand sidebar')}
      title={railExpanded ? ui('收起侧栏', 'Collapse sidebar') : ui('展开侧栏', 'Expand sidebar')}
    >
      {railExpanded ? <PanelLeftClose size={18} strokeWidth={1.7} aria-hidden="true" /> : <PanelLeft size={18} strokeWidth={1.7} aria-hidden="true" />}
    </button>
  );
  // 更多 stands for every page the four tabs do not cover.
  const moreCurrent = !NAVIGATION.some(route => inSection(route.path, location.pathname));

  const themeLabel = theme === 'dark' ? ui('切换浅色模式', 'Switch to light mode') : ui('切换深色模式', 'Switch to dark mode');
  const searchLabel = ui('搜索标的或页面', 'Search symbols or pages');

  return (
    <div className={`workspace-shell${desktop ? ' has-sidebar' : ''}${desktop && railExpanded ? ' is-rail-expanded' : ''}${floating ? ' is-rail-floating' : ''}${drawerOpen ? ' is-menu-open' : ''}`}>
      <a className="workspace-skip" href="#workspace-content">
        {ui("跳到主要内容", "Skip to content")}
      </a>
      {drawerOpen && (
        <button
          className="workspace-scrim"
          aria-label={ui("收起导航", "Close navigation")}
          onClick={() => {
            setMobileOpen(false);
            menuRef.current?.focus();
          }}
        />
      )}
      <aside
        ref={sidebarRef}
        id="workspace-drawer"
        aria-hidden={!desktop && !drawerOpen || undefined}
        className="workspace-sidebar material-sidebar hairline-end motion-spring"
        aria-label={ui("主导航", "Main navigation")}
        onClick={(event) => {
          if (floating && (event.target as Element).closest('a, .workspace-new')) setRailExpanded(false);
        }}
        onKeyDown={(event) => {
          if (!drawerOpen || searchOpen || settingsOpen || event.key !== 'Tab') return;
          const items = [...event.currentTarget.querySelectorAll<HTMLElement>('button, a')].filter(
            (item) => item.getClientRects().length > 0,
          );
          if (event.shiftKey && document.activeElement === items[0]) {
            event.preventDefault();
            items[items.length - 1]?.focus();
          } else if (!event.shiftKey && document.activeElement === items[items.length - 1]) {
            event.preventDefault();
            items[0]?.focus();
          }
        }}
      >
        <div className="workspace-brand-row">
          <NavLink to="/" className="workspace-brand motion-press" aria-label={ui("KairoTrade 首页", "KairoTrade home")}>
            <BrandMark size={24} />
            <span className="workspace-brand-name" translate="no">KairoTrade</span>
          </NavLink>
          {railExpanded && railToggle}
          <button
            className={`${ICON_BUTTON} close-mobile`}
            aria-label={ui("收起导航", "Close navigation")}
            onClick={() => {
              setMobileOpen(false);
              menuRef.current?.focus();
            }}
          >
            <X size={20} aria-hidden="true" />
          </button>
        </div>
        <nav className="workspace-nav" aria-label={ui("主导航", "Main navigation")}>
          {/* The four tabs below 1024 carry these, so the 更多 sheet hides them. */}
          <div className="workspace-nav-main">
            <span
              className="workspace-nav-indicator"
              aria-hidden="true"
              style={{ '--nav-i': Math.max(0, NAVIGATION.findIndex(route => inSection(route.path, location.pathname))), opacity: moreCurrent ? 0 : 1 } as CSSProperties}
            />
            {NAVIGATION.map(navLink)}
          </div>
          <div className="workspace-nav-more">
        <button ref={newResearchRef} className="workspace-new motion-press" onClick={newResearch} aria-label={ui("开启新研究", "New research")}>
          <span className="workspace-new-chip"><Plus size={20} strokeWidth={1.7} aria-hidden="true" /></span>
          <span>{desktop ? ui("新研究", "New") : ui("开启新研究", "New research")}</span>
        </button>
        {!desktop && (
          <button ref={drawerSearchRef} className="workspace-search motion-press" onClick={openSearch} aria-label={searchLabel}>
            <Search size={17} aria-hidden="true" />
            <span>{searchLabel}</span>
            <kbd>{MAC ? '⌘\u00a0K' : 'Ctrl\u00a0K'}</kbd>
          </button>
        )}
        {!desktop && <div className="workspace-nav-label">{ui("工作台", "Workspace")}</div>}
            {MORE.map(navLink)}
          </div>
        </nav>
        <div className="workspace-sidebar-bottom">
          <NavLink
            to={CONNECTIONS.path}
            title={CONNECTIONS.title()}
            className={({ isActive }) => `workspace-nav-link motion-press${isActive ? ' active' : ''}`}
          >
            <CONNECTIONS.icon size={20} strokeWidth={1.7} aria-hidden="true" />
            <span>{CONNECTIONS.title()}</span>
          </NavLink>
          <div className="workspace-profile">
            <button className={`${ICON_BUTTON} workspace-settings-entry`} onClick={openSettings} aria-label={ui('设置', 'Settings')} title={ui('设置', 'Settings')}>
              <Settings size={20} strokeWidth={1.7} aria-hidden="true" />
            </button>
            <button className="workspace-account motion-press" title={ui('账户设置', 'Account settings')} aria-label={ui('账户设置', 'Account settings')} onClick={openAccount}>
              <User className="workspace-account-avatar" size={22} strokeWidth={1.7} aria-hidden="true" />
              <span className="workspace-account-text">
                <b>{userEmail?.split('@')[0] || ui('个人工作台', 'Workspace')}</b>
                <span>{userEmail ? ui('已登录', 'Signed in') : preview ? ui('本地研究模式', 'Local preview') : ui('未登录', 'Not signed in')}</span>
              </span>
              <ChevronDown size={16} aria-hidden="true" />
            </button>
          </div>
          {!railExpanded && railToggle}
        </div>
      </aside>
      <div ref={bodyRef} className="workspace-body">
        <div ref={contentRef} id="workspace-content" className={`workspace-content${tape ? ' has-tape' : ''}`} tabIndex={-1}>
          <header ref={headerRef} className={`workspace-header material-chrome scroll-edge${tape ? ' has-tape-row' : ''}`}>
            <div className="workspace-bar">
              {/* The bar's leading zone; from 1000px the search sits centred between it and the actions. */}
              <div className="workspace-bar-lead">
                <NavLink to="/" className="workspace-brand motion-press" aria-label={ui("KairoTrade 首页", "KairoTrade home")}>
                  <BrandMark size={24} />
                  <span className="workspace-brand-name" translate="no">KairoTrade</span>
                </NavLink>
                {current.path !== '/' && <span ref={titleSlotRef} className="workspace-title-slot" data-title-hidden={titleFits ? undefined : ''}><strong className="workspace-title">{title}</strong></span>}
              </div>
              <button ref={searchButtonRef} className="workspace-search motion-press" onClick={openSearch} aria-label={searchLabel} title={searchLabel}>
                <Search size={17} aria-hidden="true" />
                <span>{searchLabel}</span>
                <kbd>{MAC ? '⌘K' : 'Ctrl\u00a0K'}</kbd>
              </button>
              <div className="workspace-header-actions">
                <CreditsBadge />
                <button className={`${ICON_BUTTON} theme-toggle`} onClick={onThemeToggle} aria-label={themeLabel} title={themeLabel}>
                  {theme === 'dark' ? <Sun size={17} aria-hidden="true" /> : <Moon size={17} aria-hidden="true" />}
                </button>
                {!userEmail && onSignIn && (
                  <button className={buttonVariants({ variant: 'outline', size: 'sm' })} onClick={onSignIn}>
                    {ui('登录', 'Sign in')}
                  </button>
                )}
              </div>
            </div>
            {tape && <TickerTape />}
            <div className="workspace-toast material-float" role="status" data-overlay-ok hidden={!toast}>{toast || lastToast.current}</div>
          </header>
          {notices.length > 0 && <div className="workspace-notice">
            {notices.map(notice => <StateLine key={notice} kind="empty">{notice}</StateLine>)}
          </div>}
          {children}
        </div>
        {!desktop && (
          // A floating layer the page scrolls under (the content pads --tabbar-clearance), so layout guards skip it like the toast.
          <div className="workspace-tabbar material-float" data-overlay-ok>
            {/* While the sheet is open its own 主导航 is the one landmark of that name. */}
            <nav aria-label={ui("主导航", "Main navigation")} aria-hidden={drawerOpen || undefined}>
              {NAVIGATION.map(({ path, title, icon }) => {
                const Icon = path === '/desk' ? DeskGlyph : icon;
                const label = TAB_LABEL[path] ?? title;
                return (
                  <NavLink key={path} to={path} end={path === '/'} aria-label={title()} title={title()} className={({ isActive }) => `workspace-tab motion-press${isActive ? ' active' : ''}`}>
                    <Icon size={22} strokeWidth={1.7} aria-hidden="true" />
                    <span>{label()}</span>
                  </NavLink>
                );
              })}
            </nav>
            <button
              ref={menuRef}
              type="button"
              className={`workspace-tab motion-press${moreCurrent ? ' active' : ''}`}
              aria-expanded={mobileOpen}
              aria-controls="workspace-drawer"
              onClick={() => setMobileOpen(true)}
            >
              <Ellipsis size={22} strokeWidth={1.7} aria-hidden="true" />
              <span>{ui('更多', 'More')}</span>
            </button>
          </div>
        )}
      </div>
      <OverlayPresence>{settingsOpen && (
        <Suspense fallback={null}>
          <SettingsModal
            lang={lang}
            onLanguageChange={onLanguageChange}
            onThemeChange={onThemeChange}
            userEmail={userEmail}
            onSignIn={() => { setSettingsOpen(false); onSignIn?.(); }}
            onSignOut={onSignOut}
            initialSection={settingsSection}
            onClose={() => setSettingsOpen(false)}
          />
        </Suspense>
      )}</OverlayPresence>
      <Dialog
        open={searchOpen}
        onClose={() => setSearchOpen(false)}
        title={searchLabel}
        titleHidden
        closeButton={false}
        size="md"
        className="workspace-command"
      >
        <div className="workspace-command-input">
          <Search size={20} aria-hidden="true" />
          <input
            name="workspace-search"
            autoComplete="off"
            spellCheck={false}
            value={query}
            onChange={(event) => {
              setQuery(event.target.value);
              setActiveResult(0);
            }}
            onKeyDown={(event) => {
              if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
                event.preventDefault();
                if (!results.length) return;
                const next = (activeResult + (event.key === 'ArrowDown' ? 1 : -1) + results.length) % results.length;
                setActiveResult(next);
                document.getElementById(optionId(next))?.scrollIntoView({ block: 'nearest' });
              } else if (event.key === 'Enter' && results[activeResult]) {
                event.preventDefault();
                const chosen = results[activeResult];
                // A symbol always navigates: on the desk the URL may be unchanged, and the drawer only closes on a path change.
                if ('link' in chosen) {
                  navigate(chosen.link, { replace: onDesk });
                  setMobileOpen(false);
                } else if (chosen.path !== location.pathname) navigate(chosen.path);
                setSearchOpen(false);
              }
            }}
            role="combobox"
            aria-expanded={results.length > 0}
            aria-controls="workspace-command-list"
            aria-autocomplete="list"
            aria-activedescendant={results[activeResult] ? optionId(activeResult) : undefined}
            placeholder={ui("搜索标的或页面…", "Search symbols or pages…")}
            aria-label={ui("搜索标的或页面", "Search symbols or pages")}
          />
          <button
            type="button"
            className={ICON_BUTTON}
            aria-label={ui("关闭搜索", "Close search")}
            onClick={() => setSearchOpen(false)}
          >
            <X size={18} aria-hidden="true" />
          </button>
        </div>
        {/* The closed palette stays mounted; only the open one may answer page-level [role="listbox"] checks. */}
        <div
          id="workspace-command-list"
          className="workspace-command-results"
          role={searchOpen && results.length ? 'listbox' : undefined}
          aria-label={ui("标的和页面", "Symbols and pages")}
        >
          {results.map((result, index) => 'link' in result ? (
            <Link
              key={result.link}
              id={optionId(index)}
              to={result.link}
              replace={onDesk}
              role="option"
              tabIndex={-1}
              aria-selected={index === activeResult}
              aria-label={ui(`在交易台打开 ${result.symbol}`, `Open ${result.symbol} on the desk`)}
              onClick={() => {
                setSearchOpen(false);
                setMobileOpen(false);
              }}
            >
              <CompanyLogo symbol={result.symbol} />
              {result.symbol}
              <ArrowUpRight size={15} aria-hidden="true" />
            </Link>
          ) : (
            <NavLink
              key={result.path}
              id={optionId(index)}
              to={result.path}
              role="option"
              tabIndex={-1}
              aria-selected={index === activeResult}
              onClick={() => setSearchOpen(false)}
            >
              <result.icon size={18} aria-hidden="true" />
              {result.title()}
              <ArrowUpRight size={15} aria-hidden="true" />
            </NavLink>
          ))}
          {!results.length && (
            <p>
              <CircleHelp size={18} aria-hidden="true" />
              {ui("没有找到对应的标的或页面。", "No matching symbol or page.")}
            </p>
          )}
        </div>
      </Dialog>
    </div>
  );
}
