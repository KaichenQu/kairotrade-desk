# Home page design

The Markets home uses `ResearchHome` inside `WorkspaceShell`. `/` renders `MarketsPage`, which passes `market` blocks (news, macro strip) to `ResearchWorkspace`, and `ResearchHome` lays them out as a raised market panel with index cards and flat data rows, macro beneath, and a 400px rail (composer, Recent research, news) on `.mh-grid` (`web/src/styles/market-home.css`). `/research` with no conversation shows only the composer and Recent research (`.rw-home-solo`); a run started on `/` continues there. The research rail is `.mh-rail`. Shared tokens and materials live in `web/src/styles/tokens.css` and `web/src/styles/materials.css`.

The project-level system in `/design.md` still governs palette, type and data rules. This file adds the surface, material and motion layer for the home and the shell.

## 1. Page structure

The original layout stacked the sidebar, header, ticker tape, Quotes, Today’s calendar, News and research rail as seven opaque rounded boxes on a grey canvas. The rail contained the composer and its selects at a nesting depth of two, measured with `getComputedStyle` at 1440. The current overview raises Quotes with `--shadow-sm`. Four index cards sit above the hairline data rows. The research rail sections use `--shadow-xs` and the macro strip sits on the page ground.

## 2. Surface references

| Area | Design decision |
| --- | --- |
| Quote list | Separate symbol, name, sparkline and price with hairlines. Apply the change colour to the number. Reserve a filled control for search. |
| Sidebar and header | Apply translucent material to navigation. Keep the quote panel and composer opaque. [Apple Human Interface Guidelines](https://developer.apple.com/design/human-interface-guidelines/materials) |
| Main columns | Use simple dividers between columns and plain rows for suggestions. Keep the composer first in the research rail. |
| Content modules | Place the search control in the top band. Keep the main content on the page surface with subtle section boundaries. |

## 3. Baseline audit

Six-axis score: Philosophy 2 · Hierarchy 2 · Execution 3 · Specificity 3 · Restraint 2 · Variety 3 = **15 / 30**. Findings: **2 critical · 6 major · 2 minor**.

| Severity | Tell | Where | Fix in this spec |
| --- | --- | --- | --- |
| critical | Card-in-card: rail box → composer box → select pills (depth 2) | `research.css` `.rw-home-rail`, `.rw-composer` | rail section cards and a composer field (§6) |
| critical | Page structure is a stack of 7 equal white boxes; nothing says which one matters | `workspace.css` `.workspace-sidebar`, `.workspace-header`; `ticker-tape.css`; `research.css` home block | §5 block table, §6 |
| major | Glass without purpose: `blur(28px)` under a 94 % white tint on floating cards with nothing beneath them; glass on the composer inside a white rail | `workspace.css` sidebar/header, `research.css` `.rw-composer` | §7 glass only where content passes beneath |
| major | Duplicate actions: the rail's Recent research / New research buttons repeat All history and the sidebar's New research; the breadcrumb on `/` repeats the active nav item | `ResearchHome.tsx` | §5, removed rows |
| major | Today’s calendar and News take 440×122 each to show "—" or a single headline (CSS hides all but the first news item) | `ResearchHome.tsx`, `research.css` `.rw-home-news .news-item:not(:first-child)` | §5, removed rows |
| major | Dead canvas: at 1440 the left column ends at y≈514 while the rail runs past the fold | layout | The main column keeps Quotes and macro; remaining space stays empty |
| major | At 393 the retained blocks follow the phone reading order | layout | §5 393 order |
| major | Sidebar collapse animates a layout property (`grid-template-columns 260ms`); the shared token `--transition` is `0.16s ease`, the browser default curve (its 32 uses are outside the home, in dock, screener, modals, shell, analysis, live, header and base CSS) | `workspace.css` `.workspace-shell`, `tokens.css` | §8 named easings, View Transition for collapse |
| minor | Six corner radii in one view (20, 18, 16, 11, 10, 8) | shell and home CSS | §6: fields `--r`, sheet `--radius`, nothing else rounded |
| minor | Continuous ticker scroll at half speed under reduced motion | `ticker-tape.css` | §8 edge mask only |

## 4. Shell layout

The sizes and tokens are in the [design system](system.md).

| Width | Navigation | Top bar | Gutter |
| --- | --- | --- | --- |
| ≥ 1280px | labelled sidebar, 232px (`--sidebar-expanded`), collapsible to the 56px rail (`--sidebar-rail`) | 52px, sticky inside the content scroller | 32px |
| 1024–1279px | 56px rail by default; expanded, it floats over the content | 52px | 24px |
| 681–1023px, at most 660px tall | 56px rail, as at 1024–1279px | 52px | 24px |
| < 1024px, otherwise | no sidebar; floating bottom tab bar Markets / Desk / Watch / Strategies / More | 52px with the brand mark | 24px, 16px at 600px and below |

Page width (`.workspace-research-route` in `workspace.css`, tokens in `tokens.css`): the route frame fills the main area up to 1920px (`--page-cap`, gutters included) and centres beyond it; from 1180px it is the `frame` container, so a page changes structure on its own width whether the sidebar is open or collapsed. `/desk` has no frame. At every width a main column, and so every table and list row in it, stays within 1280px (`--column-max`) and every card or stat tile within 560px (`--card-max`); where a page is wider, its side column takes the rest or the page splits.

| Page kind | Pages | Wide structure |
| --- | --- | --- |
| Workspace | `/` and its views, `/watch`, `/strategies/:slug`, `/plan`, `/journal?tab=notes` | fill the frame. From 1600px `--rail-width` is `clamp(400px, 22vw, 520px)`; `/` splits its main column in two once its grid is 1800px wide (Quotes left, macro and Strategies right, tops level); the heatmap adds tile columns from a 1000px pane. The inspector (`/strategies/:slug`, Disclosure research) and the Agent watch odds column keep 360 / 340px until the main column reaches 1280px, then take the rest. The Agent watch odds become that side column from a 1288px frame, where three 260px sources still fit beside them; below it they follow the consensus and the sources stop at three per row, so a wider window never shows fewer per row. `/plan` moves the plan text into a side column beside tiles, ranges and details from a 1377px frame |
| Collection | `/connections`, `/strategies`, `/strategies/scan` | fill the frame from 1280px (below it a 960px column). Broker groups sit side by side, 360–560px each; research service rows flow into 260px columns from 600px; the featured strategies stack in a column of at least 480px (`--lead-column`) beside the table from a 1377px frame; Scan's exit rules are a card under the list, beside it from a 1320px frame, where the list keeps 960px |
| Reading | `/research`, `/methods/price-action`, `/journal` | keep the measure: 760px on `/research` and `/methods/price-action`, 912px on `/journal`. The column and what sits beside it (case list) are centred in the main area, and the `/methods/price-action` title starts on the cases' left edge; `/journal` keeps its header and tabs at the frame's left edge on both tabs and centres only the Journal column |

Changes below 1280px, all intended:

| Page | Width | Before | After |
| --- | --- | --- | --- |
| `/watch` Agent watch sources | 600px up to a 1288px frame | 2 per row from 600px, 3 from 1600px | 260px columns, at most 3 while the odds sit below: 2 from a 552px column, 3 from 844px |
| `/watch` Agent watch odds | 1180px window up to a 1288px frame (a 1535px window with the sidebar open, 1355px collapsed) | a 300–340px side column from 1180px | under the consensus, two groups across; the side column from a 1288px frame |
| `/connections` research services | from 600px | one service per line | 260px columns, two across from about 600px |
| `/strategies/scan` exit rules | every width below a 1320px frame | a full-width section under the list (¾ width from 1024px) | a card of at most 560px under the list |
| Stat tiles | 600–1023px | 7 tiles 3 + 3 + 1, 10 tiles 3 + 3 + 3 + 1; a lone tile takes the row | 7 tiles 3 + 2 + 2, 10 tiles 3 + 3 + 2 + 2; a lone tile stops at 560px (also an odd last tile below 600px, and every tile from 1024px) |
| `/journal` | main area wider than 912px (from about 960px) | the column at the left edge | the column centred; header and tabs stay at the left edge |
| `/methods/price-action` title | 1180px and up, while the case list shrinks (about 1180–1300px) | 232px from the left edge, up to 19px right of the cases | on the cases' left edge |
| Stat tiles, labels | below 600px | a label longer than its tile cut with an ellipsis | the label wraps; the tiles of a row share their row tracks, so the values stay on one line |
| Touch targets | every width on a touch screen (`pointer: coarse`), iPads at 1180px and wider included | tickers, Source code, strategy names and signal symbols as tall as their text; the desk symbol 32–40px; the watchlist ☆ 32px over its row | each 44px tall; the desk symbol 44px (32px with a 44px hit area in a short window: 681px and wider, 660px or shorter, at any width above that); the ☆ a 44px column the row's select stops before |
| Desk volume band | windows 681–1179px wide and 660px or shorter | margin floor 10%; bars about 8px in a 212px pane | floor 6%, and the band keeps at least 18px |
| Scroll position | any content-width change (rail toggle, window resize, fold) | the view could jump, since Chromium's scroll anchoring adjusts for width only in part | the element at the top of the view stays in place (`WorkspaceShell.tsx`) |

Foldables (`tests/page-scale.spec.js`, `foldables`):

| Situation | Width × height | What the layout does |
| --- | --- | --- |
| Cover screen, portrait | 280–412 × 653–968 | the phone layout; on a touch screen every control has a 44px box of its own: links in rows of their own (tickers, Source code, strategy names, signal symbols) grow to 44px, the watchlist ☆ is a 44px column the row's select stops before, and no hit area reaches past a control's box; home actions and the Quotes head wrap at 280px; stat labels wrap below 600px; the desk zoom capsule shows whole buttons only and scrolls to the rest, the desk inset drops to 8px under 360px |
| Short phone | up to 680 × up to 660 | the desk inspector peeks as its grabber only; this holds for any phone that short, not only a cover screen |
| Short screen, landscape | 880–968 × 344–412 | the 681px+ short-window layout: rail sidebar, no tab bar, header and tab bar at most 40% of the height; the desk volume margin floor is 6% below 1180px (10% from 1180px) so the candles keep half the pane, and the volume band keeps at least 18px (tallest bar about 16px), rising into the candles' lowest band; the desk page scrolls 89px at 882 × 344, 73px at 880 × 360 and 21px at 968 × 412 to keep its candle pane; the open desk sheet is fixed under the top bar and scrolls inside itself; the rail scrolls inside itself |
| Inner screen | 690–1280 × 690–1280, 1024 × 768, 1080 × 740, 1114 × 720 | tablet layouts with cards and tiles capped at 560px |
| Fold and unfold | 344 × 882 → 690 × 829 → 829 × 690 → 344 × 882 | no reload: the route, typed text, an open dialog or drawer and the desk state stay; the shell keeps the element at the top of the view in place (`WorkspaceShell.tsx`), because Chrome's scroll anchoring adjusts only in part when the frame changes width, so the correction counts from the scrollTop before the layout; it reads the anchor when a scroll ends or the page's height changes and writes nothing while a fling is still moving; inside a scroller in the page (the home news list, the desk sheet) the anchor is that scroller, so scrolling it moves nothing on the next width change, and an ancestor with no box of its own (`display: contents`) is never the anchor; from 1180px the rail toggle keeps the top element in place the same way |
| Fold round trip | 344 × 882 → 690 × 829 → 829 × 690 → 344 × 882, or 690 × 829 and straight back | with no scroll, tap or typing in the page in between, a width the view has been at returns to its previous scroll position (within 2px), also where the wider layout clamped it; the return is held for 250ms while the page re-renders (measured at most 27ms) and then dropped, so a page that got shorter stays where it stopped; per-step anchors do not compose across one and two columns; a scroll, a tap or a key in the page, or a route change, drops the remembered positions and the top element is held per step again |
| Tabletop (`device-posture: folded`, two vertical segments) | any | the desk chart fills the top segment, its source line above the volume bars; the tool row wraps to show every tool, with no group hairlines; tools, zoom and the inspector (16px inline padding, scrolling inside itself) sit in the bottom one; dialogs and the command palette sit in the top segment, the drawer and the More sheet in the bottom one |
| Book (two horizontal segments) | any | the desk chart takes the first segment and the inspector the second, split on the fold; a segment of 520px or less (a book up to 1040px wide) gets the phone desk tools: the tool row wraps with no group hairlines, the zoom sits in the bottom band and the source line takes its own line, the drawing strip folds into its Drawings button and indicator panes default to 150px as on a phone, so nothing covers the candles or the volume; the tab bar sits in the second segment, so no tab crosses the fold; dialogs sit in the first segment, the drawer and the More sheet in the second |

Without a posture or segments none of the half-folded rules apply; 1180px and wider renders as before with a mouse. `body` and `#root` take `100dvh` after a `100vh` fallback, and `tests/unit/css-tokens.test.js` fails on a `100vh` with no `dvh` beside it.

| Destination | Path | Entry |
| --- | --- | --- |
| Markets | `/` | first main sidebar entry; first tab |
| Trading desk | `/desk` | second main sidebar entry; second tab |
| Research watch | `/watch?tab=agent` or `?tab=disclosures` | third main sidebar entry and tab; defaults to Agent watch |
| Strategies | `/strategies` | fourth main sidebar entry and tab |
| Market research | `/research` | sidebar quieter group, More sheet, command palette, new research button |
| Trade plan | `/plan` | sidebar quieter group, More sheet, command palette |
| Journal | `/journal` | sidebar quieter group, More sheet, command palette |
| Connections | `/connections` | sidebar bottom, above settings and account; More sheet |

The header observes its actual height (`--header-h`) so scroll-to-focus clearance follows the quote tape. `/desk`, `/plan` and `/journal` show their page title like every route; there is no trading switch strip and no Desk button in the top bar. `/agent-watch` and `/disclosures` replace the current history entry with the matching `/watch` tab, preserving all other query parameters and the hash. Research watch wraps the existing pages without changing their data access or owner checks. Its keyboard tabs preserve disclosure filters and browser history; visited panels retain their local state and inactive panels are inert. Leaving a tab cancels and closes its native modal dialogs, including on browser back/forward, so hidden dialogs cannot retain the top layer.

The quote tape remains a second sticky header row on `/` and `/research` at every width. Page internals remain owned by their existing features.

## 5. Blocks

### 5.1 Layout and roles

| Block | Job on this page | Decision | 1440 | 1024 | 393 | Surface |
| --- | --- | --- | --- | --- | --- | --- |
| Sidebar | Move between workspace routes; start New research and Search symbols or pages from anywhere (a symbol jumps straight to the desk); reach account and settings | keep | left column, 232 (56 collapsed) | 56px rail | bottom tab bar and More sheet | tier 1 `material-sidebar`, hairline inline-end |
| Header | Search, trading entry, account credits, sign-in and theme switch; on `/` it also carries the ticker tape | keep | sticky band over content | same | sticky band: menu, actions | tier 1 `material-chrome` + `scroll-edge` |
| Breadcrumb on `/` | none on the home: the active nav item and the Quotes heading already say where you are | **removed on `/` only**; other routes keep it | — | — | — | — |
| Ticker tape | The one place Indexes, Futures and Watchlist changes sit together, visible while the page scrolls | keep | inside the top band, second row under the actions | same | second sticky row, 40px high | inherits the band; at 393 canvas with hairline bottom |
| Quotes | Read one category's last price, change and trend; open a symbol in the trading desk. Categories in this order at every width: Watchlist / Watch picks / Indexes / Futures / Sectors | keep | main column, first block | same | first block | raised panel with index cards above flat data rows; tabs are a segmented control on `--surface-field` |
| Today’s calendar | none of its own on the home: four times and names with no context. The next release with a countdown already sits on the trading desk (`DeskEventChip`, `DeskEventBand`), and default research reads the calendar as evidence (`internal/ai/evidence_roles.go`) | **Removed** → desk event chip and band, plus research evidence | — | — | — | — |
| News | none of its own on the home: one headline, the rest hidden by CSS. The full feed lives on Market discovery: a timeline of New York clock times (`HH:MM`), translated headlines, relative age and `#TICKER` tags and the bullish/bearish symbol chip, both linking to `/desk?symbol=`, with descriptions, translation status and retry | **removed** → Market discovery (`/`) news column (`NewsFlash` in `.market-insights`) | — | — | — | — |
| Research composer (question, symbol, model, send) | Start a research run: the primary action of the page | keep | rail, first block, `position: sticky` under the band | same | inside the bottom sheet (761–999: in flow after Quotes; 601–760: same) | transparent field over the `--panel2` rail section, or a field within the bottom sheet on phones |
| Rail header actions (Recent research toggle, New research) | duplicates All history and the sidebar's New research | **removed on `/`** | — | — | — | — |
| Recent research | Reopen one of the last three results; All history opens history | keep, **hidden when empty** | rail, under the composer | same | page flow after macro | hairline rows in a rail card or on the phone canvas |
| Research trigger + bottom sheet | Bring the composer up on a phone without leaving the page | keep | — | — | floating pill bottom-right; sheet up to `--sheet-max-height` | trigger: solid `--primary`; sheet: shared `Dialog` with `--surface-overlay`, `--elev-dialog` and `--edge-highlight` |

The header (`.workspace-header`) moves inside the scroller `.workspace-content` as `position: sticky; top: 0`, so content passes beneath it and `.scroll-edge` finds its scroller. Routes on `.workspace-legacy` (`min-height: 100%`) must subtract the band: `min-height: calc(100% - var(--chrome-height))`, or /desk gains a 56px scroll.

Watch picks (`HomeMarketTable.tsx`, `WatchPicks.tsx`): the server's daily picks from `GET /api/watch-picks` (rules in `docs/REFERENCE.md` § Daily watch picks), the same list for everyone, signed out included, read only while the tab is open. Rows are the picks of the last 10 sessions, newest first; they keep the five market columns and add Selection date and Since selection (`(last - pick close) / pick close`, `—` without a last price); on phones the trend and Change % columns drop. No add, edit or remove control.

One `<TickerTape />` per width, never two (each instance opens its own live stream, `TickerTape.tsx` `createLiveEventSource`): `WorkspaceShell` renders it as the second header row on `/` and `/research` at every width (`tape` flag, no portal); `ResearchHome` renders none.


### 5.2 Motion by region

"—" means no motion. Durations and easings are the tokens in §8.

| Block | Enter | Hover | Press | Expand / collapse | Dismiss |
| --- | --- | --- | --- | --- | --- |
| Sidebar | — | item fill `--surface-hover`, `--dur-fast` `--ease-out` | `.motion-press` | ≥1280: 232px sidebar, collapsible to the 56px rail, active indicator slides between entries; <1280 overlay: `translateX(-100%)→0`, `.motion-spring` | same path back to the left |
| Header | — | icon buttons as nav items | ghost `Button` press state | — | — |
| Ticker tape | — | continuous scrolling | — | — | — |
| Quotes | — | row fill `--surface-hover` | row `:active` fill `--surface-pressed` (no scale on table rows) | segmented buttons change fill and colour with `--transition-control`; arriving rows fade with `rw-home-data-in` over `--dur-fade` | — |
| Research composer | — | — | submit `.motion-press` | textarea grows with content (no animation) | — |
| Recent research | — | `--surface-hover` | `.motion-press` | — | — |
| Bottom sheet | shared `Dialog` enter (`--dur-dialog-in`); `::backdrop` opacity 0→1 | — | trigger `.motion-press` | — | shared `Dialog` exit; drag rules §8.5 |
| Data arrival (all blocks) | values replace placeholders with an opacity cross-fade `--dur-fade`; no number ticking, no flash backgrounds | | | | |

Focus rings show instantly and are never animated.

### 5.3 States

Reuse the localized strings in code. Leave missing quotes and trends blank and preserve the timestamp of any stale values.

| Block | Empty | Loading | Error | Stale | Signed-out |
| --- | --- | --- | --- | --- | --- |
| Sidebar | — | routes are static; lazy routes show a loading `StateLine` in content, not in the nav | — | — | account row reads Signed out or Local research mode (existing) |
| Header | — | `CreditsBadge` keeps its existing states | same | same | Sign in ghost `Button` in place of the avatar |
| Ticker tape | `—` (`.ticker-tape-empty`) | symbols with `—` values | last values kept; with none, `—` | values kept, group label in `--text2`, colour still only from observed change | same as signed-in, preview watchlist |
| Quotes | Watchlist with no symbols: No favourites; Watch picks with none: No watch picks. Without `market=` the tab defaults to Watchlist for a signed-in user with symbols, else Indexes | rows with names and `—` cells; Quotes pending; Watch picks reading: Loading watch picks… | `—` cells; Quotes stale when cached values exist; Watch picks read failure: Watch picks unavailable with Retry, other tabs unaffected | Quotes stale | Watchlist uses the local preview watchlist; Watch picks shows the same picks |
| Research composer | — | capabilities checking: submit disabled (existing `researchConfigState`) | existing capability error line | — | existing gated state from `researchConfigState` (unchanged) |
| Recent research | block hidden | local, no loading state | — | — | local preview history, hidden when empty |
| Bottom sheet | — | — | — | — | contains the signed-out composer state |

## 6. Surface model

The home uses ground, card, raised and overlay tiers; the composer remains a field inside the research rail.

| Tier | Token / class | Used by | Separation from neighbours |
| --- | --- | --- | --- |
| 0 canvas | `--surface-canvas` | page ground and macro | whitespace `--space-block`; hairlines inside data areas |
| 1 chrome | `.material-chrome`, `.material-sidebar` | top band (with ticker on `/`), sidebar | material change against the canvas; `scroll-edge` hairline under the band once content scrolls; sidebar hairline inline-end |
| 1 card | `--panel`, `--panel2` | research rail sections | top highlight and `--shadow-xs` |
| 2 raised | `--panel` for the Quotes panel, `--surface-raised` for all four index cards | Quotes panel and index cards | `--shadow-sm` and a top highlight |
| 3 overlay | `.ui-dialog`, `.app-select-content` | shared dialogs use `--surface-overlay` and `--elev-dialog`. Select popovers use `--material-raised` and `--elev-popover` | modal backdrop uses `--scrim` |
| field | `--surface-field` | segmented-control track, search field | fill and radius `--r` |

States on canvas: `--surface-hover`, `--surface-pressed`, `--surface-selected`.

| Token | Light | Dark |
| --- | --- | --- |
| `--surface-canvas` | `var(--bg)` | `var(--bg)` |
| `--surface-field` | `var(--panel2)` | `var(--panel2)` |
| `--surface-hover` | `--text` at 5 % | `--text` at 5 % |
| `--surface-pressed` | `--text` at 9 % | `--text` at 9 % |
| `--surface-selected` | `var(--accent-bg)` | `var(--accent-bg)` |
| `--hairline` | `var(--border)` | `var(--border)` |
| `--hairline-strong` | `var(--border-strong)` | `var(--border-strong)` |
| `--hairline-width` | 1px; 0.5px at ≥2dppx | same |

Values: `docs/design/system.md` §1. `--bg` and `--panel` keep their names and roles: other routes' content still uses them (only the shared shell around them changes, §4). The shell uses `--surface-canvas`.

## 7. Materials

### 7.1 Translucent surfaces

Glass (`backdrop-filter`) only where content can pass beneath it:

- top band: the content scroller runs under it (the band is `position: sticky; top: 0` inside `.workspace-content`, §5.1);
- sidebar: below 1280 it overlays content when expanded; at ≥1280 nothing passes beneath it, so it reads as a flat material change and the blur costs nothing visible;
- bottom sheet and popovers: over the page and scrim.

Never glass: Quotes, Recent research and the composer. The ticker inherits the header material at every width.

The ticker is a 40px sticky header row below the 52px bar on both quote routes.

### 7.2 Material values

Tint, solid and raised values: `docs/design/system.md` §1. Existing blur, reduced-transparency and high-contrast fallbacks remain.

### 7.3 Text contrast

Measurements use WCAG relative luminance in sRGB. The material check composites the chrome tint at its own alpha over `--panel` and over `--bg` (`tests/nav-shell.spec.js`); text tiers and accent text must remain ≥4.5:1. Green and red retain their market-only roles.

### 7.4 Text on glass (vibrancy rules)

- Secondary text on glass is weight ≥ 500. On the chrome band and on the collapsed sidebar over the canvas it may be `--text2` or `--text3` (`--text3` passes AA there at the realistic worst case). On the sidebar drawer over content and on the raised material (sheet, popovers) it is `--text2` only: `--text3` drops to 3.24 / 3.36 on the drawer over solid ink and 4.12 / 3.87 on raised over solid ink.
- Numbers on the ticker keep weight 600 (existing).
- Selected shell navigation and watch tabs use `--accent` text on `--accent-bg`, with the sidebar indicator also carrying a blue inline-start edge. Market direction remains encoded by the sign as well as colour.

## 8. Motion

### 8.1 Tokens

| Token | Value | Use |
| --- | --- | --- |
| `--ease-out` (existing) | `cubic-bezier(0.22, 1, 0.36, 1)` | colour and fill changes, scrim fade-in |
| `--ease-in` | `cubic-bezier(0.7, 0, 0.84, 0)` | opacity fade-out of something leaving |
| `--ease-in-out` | `cubic-bezier(0.65, 0, 0.35, 1)` | state toggles without spatial motion |
| `--ease-spring` | `linear()` sampled from a critically damped spring (damping ratio 1.0); falls back to `--ease-out` where `linear()` is unsupported | every spatial transition |
| `--dur-press` | 100ms | press-down scale |
| `--dur-fast` (existing) | 120ms | hover colour and fill |
| `--dur-fade` | 150ms | watch-tab cross-fades |
| `--dur-spring-quick` | 370ms | sidebar active-item indicator, tab thumb, press release |
| `--dur-spring-sheet` | 440ms | spring with response 0.30s: sheet open and close by tap |
| `--dur-spring` | 510ms | spring with response 0.35s: sidebar overlay, repositioning |
| `--dur-normal` (existing) | 220ms | theme switch View Transition |

A critically damped spring has the same shape at every response, `x(u) = 1 − (1 + u)·e^(−u)` with `u = ω·t`, `ω = 2π / response`. The `linear()` curve samples it up to 99.9 % settle (`u = 9.23`), so duration = 1.469 × response. That is why one `--ease-spring` serves all three durations. No overshoot anywhere (design.md: no decorative bouncing).

Use springs for position and scale. Hover, fill and colour changes use `--dur-fast` and `--ease-out`. Cross-fades use `--dur-fade`.

`--ease-in` and `--ease-in-out` are unlayered `:root` properties, so they also replace Tailwind's theme values behind the `ease-in` / `ease-in-out` utilities (nothing uses those utilities today).

`--transition` is `var(--dur-fast) var(--ease-out)` (120ms) and stays defined for the 21 declarations that use it, including `--transition-control`; new and rewritten code uses the tokens above.

### 8.2 Classes (`materials.css`)

The bottom sheet no longer has classes here: `.motion-sheet` and `.material-scrim` were removed when the sheet moved onto the shared `Dialog` (§8.5).

| Class | What it does |
| --- | --- |
| `.motion-spring` | transitions `transform` and `opacity` with `--dur-spring` `--ease-spring` |
| `.motion-press` | `:active` scales to 0.97 in `--dur-press`; release springs back with `--dur-spring-quick` |
| `.material-chrome`, `.material-sidebar` | §7; dialogs and select popovers use their own surface rules |
| `.hairline-end` | inline-end border in `--hairline`; other edges set `border-*` in their component rules |
| `.scroll-edge` | bottom hairline that fades in over the first 8px of the nearest scroller (`animation-timeline: scroll()`); visible at rest where scroll timelines are unsupported and on pages too short to scroll (the timeline is inactive there) |

`materials.css` is imported right after `tokens.css` in `web/src/index.css`, in the `components` layer. `research.css` and `ticker-tape.css` are unlayered (imported from their components) and always win over it. `workspace.css` is in the same `components` layer and comes later, so it wins at equal specificity but loses to the higher-specificity material rules (`.motion-press:active:not(:disabled)`). Either way, adopting a class means deleting the declarations it replaces (`background`, `backdrop-filter`, `border`, `border-radius`, `box-shadow`, `transform`, `transition`) from the route rule.

`.motion-press` sets the whole `transition` list (transform, background-color, color); a control that needs more properties lists them in its own rule.

Within the shell, reduced motion makes sheet and drawer visibility changes immediate (§8.4). The bottom sheet still uses the shared `Dialog` (§8.5).

### 8.3 Interruptibility

- Spatial motion is a CSS transition on `transform` or `opacity`. Changing the class or inline value mid-flight retargets from the current computed value; nothing waits for a transition to finish.
- No `setTimeout` or `transitionend` gate may block input or state. State changes immediately; the visual catches up.
- Never animate `width`, `height`, `top`, `left`, `margin`, `padding` or `grid-template-*`. Layout changes that must look continuous may use `document.startViewTransition` to animate snapshots. A second navigation skips the active transition. Ordinary route entry lasts 320 ms after a 120 ms delay, route exit lasts 200 ms, and shared elements use 520 ms. The `::view-transition` overlay has `pointer-events: none`.
- Gesture-driven motion (the sheet) reads the live value before taking over and hands back to a CSS transition on release (§8.5); release velocity decides open or closed but is not carried into the spring.

### 8.4 Reduced motion

Within `WorkspaceShell`, `prefers-reduced-motion: reduce` disables transitions and animations, including the sidebar active indicator, drawer, route entrance and research-watch cross-fade. The inherited `--dur-instant` becomes `0s` so the legacy global duration clamp also resolves to zero. The hidden drawer remains inert; its visibility changes immediately. The indicator normally translates by 48px per main entry with `--dur-spring-quick`; watch panels cross-fade with `--dur-fade` and discrete display transitions.

### 8.5 Bottom sheet gesture (≤ 600)

Every bottom sheet is the shared `Dialog` (`web/src/components/ui/Dialog.tsx`): at ≤ 600 a `Dialog` that is not `size="xl"` and not a `Drawer` renders as a sheet pinned to the bottom edge, and its header is the drag handle. The Research composer on `/` at ≤ 600 is one of them; every other sheet gets the same gesture. Constants live next to the gesture code:

| Name | Value |
| --- | --- |
| `SHEET_DRAG_THRESHOLD_PX` | 10 |
| `SHEET_DISMISS_FRACTION` | 0.3 |
| `SHEET_DISMISS_VELOCITY` | 600 px/s |
| `SHEET_VELOCITY_WINDOW_MS` | 100 |
| `SHEET_RUBBER_BAND` | 0.55 |

Units: positions in px (`translateY`, positive is down), velocity in px/s.

**Mounting.** The sheet is a native `<dialog>` opened with `showModal()`; its scrim is the `::backdrop`. Open and close run the shared dialog transitions in `ui.css` (§9 of the redesign spec). JS writes inline `transform` and `--sheet-progress` only during a drag and clears them when it ends, so the CSS owns every resting state.

Rules:

1. **Where a drag starts.** The dialog header only (title row and close button; a press on a button never starts a drag). At ≤ 600 the header has `touch-action: none` and a 32 × 4 grabber drawn by `::before`. The body scrolls natively with `overscroll-behavior: contain`; a drag never starts from it.
2. **Commit.** After `SHEET_DRAG_THRESHOLD_PX` of vertical movement: read the live position (`new DOMMatrix(getComputedStyle(sheet).transform).m42`), write it inline, then set `data-dragging` (transitions off on the sheet and its backdrop) and call `setPointerCapture`. Reading first means a drag that interrupts a spring-back starts from where the sheet is, not where it was heading.
3. **Tracking.** `translateY = startY + (pointerY − grabY)`, 1:1. The backdrop opacity follows `--sheet-progress = clamp(0, 1 − translateY / sheetHeight, 1)`, written inline on the dialog and inherited by `::backdrop`.
4. **Rubber-band.** Above the open position the sheet resists: shown offset `= (x · h · c) / (h + c · |x|)`, with `x` the finger's overshoot, `h` the sheet height, `c = SHEET_RUBBER_BAND`.
5. **Release.** Velocity is measured from `translateY` samples over the last `SHEET_VELOCITY_WINDOW_MS`, plus the release point, so a finger that stops before lifting has no velocity. The sheet closes when it is at least `SHEET_DISMISS_FRACTION · sheetHeight` down, or when it is below the open position and moving down at `SHEET_DISMISS_VELOCITY` or faster. `pointercancel`, or a dialog that is not dismissible (dirty form, request in flight, open Select), always springs back.
6. **Close.** The sheet's inline `transform` goes to `translateY(sheetHeight)` and `onClose()` runs; the dialog's exit transition (`--dur-dialog-out`, `--ease-in`) carries it off screen while it fades. Focus returns to the element focused before the dialog opened (the Research trigger), through the same path as Esc and the close button.
7. **Spring back.** `data-releasing` replaces `data-dragging` and the inline `transform` is cleared, so the sheet returns to 0 over `--dur-spring-sheet` with `--ease-spring` (critically damped, no overshoot). `transitionend` removes `data-releasing`.
8. **Other dismissals.** Close button, backdrop tap and Esc are unchanged (spec §5 I3–I5); keyboard users never need the gesture.
9. **Reduced motion.** Drag still tracks 1:1 (direct manipulation). Spring back is instant, because the reduced-motion rule leaves `transform` out of the transition list. Within the shell, a close is immediate. The next open clears the inline `transform`.

Checks: `tests/research-workspace.spec.js` › 研究抽屉下拉手势 (touch emulation at 390: a drag past the threshold closes and focuses the trigger, a 40 px drag held before release springs back, a fast 80 px flick closes).

## 9. Token index

Active tokens in `tokens.css`, grouped. Existing names (`--bg`, `--panel`, `--material*`, `--glass*`, `--ease-out`, `--dur-fast`, `--dur-normal`, `--transition`) keep working.

- Surface: `--surface-canvas`, `--surface-field`, `--surface-hover`, `--surface-pressed`, `--surface-selected`
- Hairline: `--hairline`, `--hairline-strong`, `--hairline-width`
- Material: `--material-chrome-tint`, `--material-chrome-solid`, `--material-chrome-blur`, `--material-chrome-saturate`, `--material-sidebar-tint`, `--material-sidebar-solid`, `--material-sidebar-blur`; select popovers use the separate `--material-raised` surface token
- Layout: `--sidebar-width`, `--chrome-height`, `--rail-width`, `--sheet-max-height`, `--space-gutter`, `--space-block`, `--space-column`
- Motion: `--ease-in`, `--ease-in-out`, `--ease-spring`, `--dur-press`, `--dur-fade`, `--dur-spring-quick`, `--dur-spring-sheet`, `--dur-spring`
- Type: `--font-sans`, `--font-numeric`, `--font-mono`, `--font-code`, `--text-2xs` … `--text-2xl`, `--weight-regular|medium|semibold|bold` (§11), `--tracking-display` (−0.01em, Latin and numerals ≥ 20px; CJK headings stay at 0), `--tracking-label` (0.01em, ≤ 11px), `--leading-display` (1.2), `--leading-body` (1.5)
- Runtime: `--scrim-progress` (default 1 in `tokens.css`; JS sets it inline during a sheet drag)

## 10. Contrast calculation

Read the current hexadecimal values from `getComputedStyle(document.documentElement).getPropertyValue('--token')` in each theme. Convert each sRGB channel `c` to linear light with `c / 12.92` for `c ≤ 0.04045`, otherwise `((c + 0.055) / 1.055) ** 2.4`. Relative luminance is `0.2126 R + 0.7152 G + 0.0722 B`; contrast is `(lighter + 0.05) / (darker + 0.05)`. Material composites use `alpha × tint + (1 − alpha) × backdrop` in sRGB before linearization.

## 11. Typography history

The UI has used platform fonts since November 2026. The tables below record an earlier Geist experiment and its measurements. See [the design system](system.md#2-type) for the current stack.

### 11.1 Shortlist

| Candidate | Source | For | Against | Verdict |
| --- | --- | --- | --- | --- |
| Inter | Dashboard font shortlist | the most common dashboard face, full tabular set | common in dashboards | rejected |
| IBM Plex Sans | Dashboard font shortlist | built with a CJK sibling (Plex Sans SC), tabular figures | reads as IBM's corporate voice, which the product does not share; not downloaded or measured here | runner-up |
| Fira Sans + Fira Code | Dashboard font shortlist | humanist, clear at small sizes | static weights only (one file per weight); a mono for data makes the Quotes table read like a terminal | rejected |
| **Geist** | Technical typography shortlist | one variable file covers 400–700, including the 550 and 650 the CSS uses (the three `font-weight: 800` badges in `dock.css` and `analysis.css` render at 700); `tnum` gives all ten digits the same 600-unit advance; x-height 530 / cap 710 on a 1000 UPM sits close to SF Pro and PingFang SC, so Latin inside Chinese lines keeps an even colour | no slashed zero (`zero` is absent); popular in developer tools | **chosen** |

Checked in the font file itself (fontTools): GSUB has `tnum`, `pnum`, `case`, `frac`, `sups`, `ss01`–`ss11`; digit advances are 663 / 384 / 619 / 613 / 615 / 626 / 593 / 524 / 604 / 593 proportional and 600 for every digit with `tnum`.

### 11.2 Font loading measurements

The Geist 1.8.2 subset was 23,692 bytes at weights 400–700. Its 1.30 em line box was about 9% taller than SF Pro's. Chinese and common punctuation used platform fonts.

First-load CLS with a preloaded font and `font-display: swap` on the home route, using fixtures in a cold Vite context. Each value is the median of three runs.

| Variant | 1440x900 | 393x852 | Geist rendered | Shift after 300 ms | Font request start |
| --- | --- | --- | --- | --- | --- |
| A. Font served normally | 0.0179 | 0.0238 | yes, 6 of 6 | none (one 0.0179 shift at 458 ms in the first 1440 run, ticker tape) | 3–10 ms |
| B. Font delayed 600 ms | 0.0215 | 0.0278 | yes, 6 of 6 | 0.0006 at 1440 (about 620 ms), 0.00014 at 393 (about 625 ms) | 3–4 ms |

Before the preload (optional / swap comparison); `Geist rendered` is a width test of "0123456789 NVDA" in Geist vs monospace:

| Variant | 1440x900 | 393x852 | Geist rendered after 3 s | Shift after 300 ms from the font |
| --- | --- | --- | --- | --- |
| 1. Font blocked (request aborted) | 0.0244 | 0.0298 | no (FontFace `error`) | none |
| 2. `swap`, font served | 0.0223 | 0.0295 | yes | none |
| 3. `optional`, font served | 0.0244 | 0.0298 | 2 of 6 loads (arrival races the 100 ms block period) | none |
| 4. `swap`, font delayed 600 ms | 0.0249 | 0.0299 | yes, 6 of 6 | 0.00051 at 1440, 0.00008 at 393, at about 670 ms |
| 5. `optional`, font delayed 600 ms | 0.0244 | 0.0298 | no, 0 of 12 (FontFace `loaded`, never applied) | none |

In the blocked-font runs, fixture data arriving at 125–200 ms caused the layout shift. With a 600 ms font delay and `swap`, the font replacement added 0.0006 CLS at 1440 px and 0.00014 at 393 px.

## 12. Palette

The palette and contrast rules are in the [design system](system.md#1-surfaces).
