# KairoTrade interface

## Direction

Modern minimal financial workspace. Robinhood Legend is a public reference for modular chart panels and linked context; Apple Design informs immediate feedback, restrained materials, and reversible motion. All studied features run as original local components; reference websites are never embedded or used as destinations for feature actions. Existing data services remain authoritative.

## Hierarchy

| Surface | First view | On request |
| --- | --- | --- |
| Research | Question, symbol, research action | Sources, history, connection details |
| Trading desk | Price, chart, candle structure | Method, price-action evidence, model analysis |
| Disclosures | Direction, concentration, disclosure lag | Calculation method, source coverage, raw records |
| Settings | Category navigation and current values | Provider configuration and account actions |
| Options | Call and Put columns with buy/sell choices | Manual premiums, expiry payoff, custom combinations, fees and comparisons |

## Palette

Apple white in light mode (`#f5f5f7` ground, white cards) and space black in dark mode (`#0d0d0f` ground, `#1c1c1e` cards); cards separate from the ground by fill alone. One blue marks the primary action, the current selection and state. Green and red describe observed market changes, never product decoration or forecast confidence. Market gain/loss colors can switch between US and Chinese conventions independently of language. Every text tier meets WCAG AA on `--bg` and `--panel`, and every control boundary 3:1 (`docs/design/system.md` §1). Existing chart color tokens remain hexadecimal because Lightweight Charts parses them directly.

## Typography

One family: the platform face (San Francisco on Apple devices; PingFang SC, Microsoft YaHei or Noto Sans SC for Chinese); no web font is downloaded. Figures use the same face with tabular numerals; only code and ids use `--font-code`. Sizes run on the steps 11, 12, 13, 14, 16, 20, 24, 28 and 40px, weights 400/500/600, four line-heights and normal tracking (display tracking from 20px up): `docs/design/system.md` §2. Headings carry no slogans or repeated explanatory lines.

## Interaction

Controls respond on press and retain visible keyboard focus. Motion is short and interruptible, with no decorative bouncing. Reduced-motion users receive static transitions or short opacity changes. Details expand through explicit accessible controls; source and timing metadata remain available.

Research roles use original 3D soft character portraits in cream, blue and sage. Small black bead eyes, organic silhouettes and tactile lighting carry their identity; the technical researcher wears fine glasses. Transparent WebP assets are local, with full-resolution PNG sources retained. Reduced-motion disables hover movement. News occupies a bounded scrolling list with details revealed on demand. Watchlist content is opaque, with compact two-column futures and readable stock rows.

## Data

Directional candle counts and candle volume are OHLC-derived observations, not buy/sell order flow, holdings, or future return probabilities. Incomplete windows show insufficient data. Answer charts use validated OHLC with linear time and price axes; explicit numeric tables can produce labeled text-price diagrams without invented candles. Local price-action rules and original schematic SVGs require no external handbook. Broker sessions, private prompts, and credentials never enter the public Redis cache.

## Implementation

Tokens live in `web/src/styles/tokens.css`. Workspace, research, disclosure, and chart styles consume those tokens. Existing Lightweight Charts remains the price renderer; no new chart dependency is required for the small derived-data visualizations.
