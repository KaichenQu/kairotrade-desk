# KairoTrade design system

Use one type scale, shared UI controls and the palette in `web/src/styles/tokens.css`. The light theme uses a near-white canvas and the dark theme uses a near-black canvas. Keep token names stable when adjusting values.

## 1. Surfaces

Model: a ground plus filled cards. Cards have a quiet layered shadow and top-edge highlight; they separate from the ground by
fill and elevation. Hairlines live inside cards (row separators). Never a card inside a card: an inner group is
a hairline-separated block or a `--panel2` well.

| Token | Light | Dark | Role |
|---|---|---|---|
| `--bg` | `#f5f5f7` | `#0d0d0f` | page ground |
| `--panel` | `#ffffff` | `#1c1c1e` | cards, tables |
| `--surface-overlay` | `var(--panel)` | `var(--panel2)` | shared dialog background |
| `--panel2` | `#e8e8ed` | `#2c2c2e` | wells, hover, segmented track, secondary button |
| `--border` | `#d2d2d7` | `#38383a` | hairlines |
| `--border-strong` | `#c7c7cc` | `#48484a` | emphasised dividers, hover outlines |
| `--border-control` (new) | `#86868b` | `#6e6e73` | input / select boundary (3:1); map `--color-input` to it |
| `--text` | `#1d1d1f` | `#f5f5f7` | primary text, all headings |
| `--text2` | `#424245` | `#a1a1a6` | secondary text |
| `--text3` / `--text-muted` | `#6e6e73` | `#86868b` | labels, table heads, meta |
| `--primary` | `#0071e3` | `#0071e3` | filled primary button only |
| `--primary-fg` | `#ffffff` | `#ffffff` | |
| `--primary-hover` | `#0068d1` | `#0068d1` | |
| `--accent` / `--accent-l` | `#0066cc` | `#339cff` | links, current selection text, focus ring |
| `--accent-bg` | `color-mix(in srgb, #0071e3 10%, var(--panel))` | `color-mix(in srgb, #2997ff 18%, var(--panel))` | selected fill |
| `--market-green` | `#1c7934` | `#30d158` | |
| `--market-red` | `#cd0014` | `#ff6259` | |
| `--market-*-soft` | `color-mix(in srgb, <signal> 10%, var(--panel))` | same at 16% | |
| `--warn` | `#a84800` | `#ff9f0a` | |
| `--aside` | `var(--text3)` | `var(--text3)` | |
| `--chart-axis` | `#6e6e73` | `#86868b` | hex literal: lightweight-charts reads it |
| `--chart-volume` | `#c7c7cc` | `#48484a` | hex literal |
| `--overlay-scrim` / `--scrim` | `rgb(0 0 0 / .32)` | `rgb(0 0 0 / .56)` | |

The primary hover, light market green, both market reds and dark accent preserve their hues with lightness adjusted for 4.5:1 text contrast. Dark `--accent-bg` still mixes `#2997ff`.

- Chrome (top bar) and sidebar are translucent materials over the ground: light `rgb(250 250 252 / .8)`
  (solid fallback `#fafafc`), dark `rgb(22 22 23 / .8)` (solid `#161617`), `backdrop-filter:
  saturate(180%) blur(20px)`. Keep the existing `prefers-reduced-transparency` and `prefers-contrast`
  fallbacks. Dialogs and popovers stay opaque.
- Raised layers (popover, menu, select list): light `#ffffff` with `--elev-popover: 0 0 0 1px rgb(0 0 0 / .06),
  0 8px 28px rgb(0 0 0 / .12)`; dark `#2c2c2e` with `0 0 0 1px rgb(255 255 255 / .08), 0 12px 32px rgb(0 0 0 / .5)`.
  Dialog elevation is one step deeper on the same recipe. `--shadow`, `--shadow-xs`, `--shadow-sm` express increasing elevation.
- `meta[name=theme-color]` and the settings preview swatches follow `--bg`: light `#f5f5f7`, dark `#0d0d0f`
  (four places: `contexts/ThemeContext.tsx`, `public/theme-init.js`, `index.html`, `styles/settings.css`).
- Accent is used for three things only: the primary action, the current selection, and state. The sidebar's
  current item is a neutral `--panel2` fill with `--text` at weight 600, not accent.
- `data-market-colors="cn"` keeps swapping `--up`/`--dn`. Direction is never colour alone: keep the sign or
  the triangle glyph next to every change figure.
- Every text/ground pair is at least 4.5:1 and every control boundary at least 3:1, in both themes. The
  values above were chosen to pass on both `--bg` and `--panel`; `--text3` and the signal colours do not
  pass on `--panel2`, so small text on a `--panel2` well uses `--text` or `--text2`. Verify numerically
  and, if a pair fails, change lightness only (never hue) and say so in the PR body.
- Row and list-item hover is a tint, not a surface: `color-mix(in srgb, var(--text) 5%, transparent)`.
  `--panel2` as a hover fill drops `--text3` and the signal colours under 4.5:1.
- A group inside a dialog or a card (a plan card in the plans dialog, a quote block) is a `--panel2` well
  with radius 12 and no border. A secondary button that sits on a well uses the segmented-thumb fill
  (`--seg-thumb`: light `#ffffff`, dark `#636366`) so it does not vanish.
- Errors use the existing `--danger` token (fixed red in both market-colour conventions), next to the
  field, never colour alone: the message text states the problem.
- Indicator and compare palettes in `lib/indicators.ts`, `components/MarketCompare.tsx` and any other
  theme-independent series colours: one hue per Apple system colour family, each at least 3:1 on both
  grounds. No purple-to-blue gradient anywhere.

## 2. Type

One family. System font first so Apple devices render San Francisco with its own optical sizes and
tracking; no web font is downloaded.

```
--sans: -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", Roboto, "Helvetica Neue",
        "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "Noto Sans SC", sans-serif;
--font-numeric: var(--sans);      /* figures: same face, tabular-nums forced on every element in base.css */
--mono, --font-mono: var(--font-numeric);
--font-code: ui-monospace, "SF Mono", Menlo, Consolas, monospace;   /* code and ids only */
```

- Sizes stay on the existing steps: 11, 12, 13, 14, 16, 17, 20, 24, 28, 40 px. No other size anywhere.
  17 (`--text-17`) is the section heading (`--type-heading`, 17/24); the page title is `--type-title`, 28/34.
  The four raw px sizes in `research.css` and the `legacy-text-*` tokens map to the nearest step.
- Weights: 400, 500, 600. Nothing heavier (`--weight-bold` aliases 600; the 650 in research answers becomes 600).
  Headings are one weight (600) and one colour (`--text`).
- Line-height, four tokens, nothing else: `--leading-tight: 1.2` (20 px and up), `--leading-snug: 1.35`
  (labels, table rows, controls), `--leading-body: 1.5` (UI text), `--leading-prose: 1.7` (long Chinese
  answers and notes). The `--type-*` shorthands stay the only way to set a role and keep their px
  line-heights on the 4 px grid: 11/16, 12/16, 13/20, 14/20, 16/24, 17/24, 20/24, 24/28, 28/32, 40/44;
  the page title's 28/34 is the one exception.
- Letter-spacing, two values, nothing else: `normal` everywhere, and `--tracking-display: -0.015em` on
  text of 20 px and up. `--tracking-numeric`, `--tracking-numeric-display` and `--tracking-label` become `0`.
  No positive tracking, no `text-transform: uppercase`, no small caps. Table heads, tags and nav links are
  the body face one step smaller, sentence case.
- Figures: tabular numerals, right-aligned in tables, units in `--text3` one step smaller. `base.css` forces
  `tabular-nums` with `!important` on every element, because each `font:` shorthand resets it; prose that
  needs proportional figures has to change that rule first.

## 3. Shape, space, motion

- Radius per nesting level: dialog `20px` (add `--radius-2xl`), card `--radius-card: 16px`, popover `12px`,
  control `--radius-control: 8px`, chip `6px`, pill `999px` for the segmented thumb and avatars only.
- Spacing stays on the existing 4 px scale. Card padding 20 px, gap between cards 16 px, page gutter as is.
- Control heights as tokenised today (32 / 36 / 40, 44 on coarse pointers). Inputs keep 16 px text on touch.
- Motion expresses state only: existing duration and easing tokens, `transform` and `opacity` only, never
  `transition: all`, never animate width/height/top/left. Buttons respond on press: `:active { transform:
  scale(.97) }` over `--dur-micro`. Every animation keeps its `prefers-reduced-motion` fallback.
- Focus: every interactive element shows `:focus-visible` instantly: `outline: 2px solid var(--accent);
  outline-offset: 2px`.

## 4. Components

Reuse `web/src/components/ui/*` (Button, Dialog, Drawer, PageHeader, Section, Segmented, Select,
StateLine) and `lucide-react` icons (16 or 20 px, one stroke width). Do not write a new component where one
of these fits. Where three or more call sites hand-style the same element, give them one shared class in
`styles/ui.css` (`.ui-input`, `.ui-badge`, `.ui-table`) instead of a new React component. If a control is
missing entirely, take the shadcn/Radix version and theme it with these tokens; never invent one.

- Button: one primary style per screen (filled `--primary`); secondary is `--panel2` fill; ghost is text only.
- Segmented: `--panel2` track, `--panel` thumb (dark: `#636366` thumb), 600 on the current item.
- Input: `--panel` fill, 1 px `--border-control`, radius 8, focus ring as above.
- Badge / chip: one recipe: 12/16, radius 6, signal colour text on that colour mixed 12% into the surface.
- Table: head row 12/16 `--text3` weight 400; rows 44 px (36 px dense), hairline separators, first column
  sticky under 60rem, figures right-aligned; no zebra, no outer border.
- Section (`card` variant): filled `--panel`, radius 16, padding 20, title 14/20 600, no border.
- Loading, empty, error and full states for every region that loads data, through `StateLine` and
  skeletons with `aria-busy`.

## 5. Copy

- No muted description or subtitle under a heading, section title, card title or dialog title. No eyebrow
  above a heading. A line stays only if it carries a number, a name, a threshold, a source or a decision.
- Descriptive text is allowed only when it states a non-obvious consequence, and it sits next to the
  control it describes, never under the section heading.
- Dialog descriptions are omitted unless they carry such a consequence.
- No middle-dot-joined meta strings (`A · B · C`), no arrows glued to link text, no decorative status dots,
  no emoji as icons. Split a joined string into separate elements (a badge and a figure) or drop the parts
  that are not data.
- Headings are short noun phrases. Never show an AI-model vendor name in the UI.
- English is the default. Write strings in both languages through `ui(zh, en)` or `text(zh, en)`.
- Missing market data stays missing. Leave unavailable values blank or show `—`. Keep the original timestamp when showing a stale quote.
- Disclaimers, consent and legal text are never reworded or removed.

## 6. Gates

Use shared tokens for colour and typography, visible focus on controls, and reduced-motion fallbacks.
Check the CSS token tests and the layout suite across viewport widths. For TypeScript, run
`npm --prefix web exec -- tsc --noEmit -p web`.

## Depth

| Tier | Surface | Elevation | Use |
|---|---|---|---|
| Ground | `--bg` | none | Page canvas |
| Card | `--surface-card` | `--shadow-xs`, `--edge-highlight` | Content modules |
| Raised | `--surface-raised` | `--shadow-sm` | Lead modules and menus |
| Overlay | `--surface-overlay` | `--elev-dialog` | Dialogs and drawers |

Dark surfaces step from `--bg` through `--panel` to `--panel2`; the top-edge highlight remains visible when ambient shadow is faint. Tables, chart canvases and forms generally receive elevation only. The market comparison form (`.market-compare-form`) uses `--panel`, a `--hairline` border and `--shadow-xs` on its outer shell.

## Motion

Motion Kit 0.1.0 is self-hosted at `/kit/0.1.0/` and initialized by `mountMotionKit` in `main.tsx`. Lazy React nodes and body portals are discovered after insertion. Use `data-mk` for declarative effects; do not set a transition on that host. Pointer-following effects require fine hover and no reduced-motion preference. `spotlight` has a gated registration because the pinned kit entry does not gate its listener.

React retains control of tab selection, accordion state, dialog focus, Select portals and drag gestures. Their kit entries mutate attributes, panel visibility or dialog state independently; the kit dropdown also leaves a document listener per mount. Select releases its focus and scroll locks on close while an inert copy animates out. The sidebar’s New research glyph follows fine pointers with a 16 px radius and a fixed button hit area. The mobile More button opens a sheet with a separate close button, so its ellipsis stays consistent. `Number` renders the current observed quote at full opacity with a single accessible label. Index tiles reserve a minimum width. The desk uses the width of the current price so its change stays beside it. Changes move the complete new value as one unit over 520 ms, and reduced motion displays the update immediately. Loading placeholders settle; they do not run endless animations. `motionKit()` exposes imperative feedback and toast calls for real asynchronous actions only.
