# Trade plan

| Decision | Scope |
| --- | --- |
| Layout | A range chart and a full details table. The wide layout places the editor beside the main column. Medium layouts put the table below the chart and editor. Phones use one column. |
| Storage | Plan text and risk budget stay in account-scoped local storage. The feature has no server storage, sharing, export, or journal integration. |

## Layout

| Area | Desktop | Phone (≤600 px) |
| --- | --- | --- |
| Workspace shell | 52 px header. At ≥1280 px, the 232 px sidebar can collapse to a 56 px icon rail. From 1024 to 1279 px it defaults to the rail. | 52 px header and floating bottom tabs. |
| Page | The route frame fills the main area up to 1920 px and centres above that width. Sections supply inline gutters. Bottom padding uses `--space-10`. | The gutter is 16 px. |
| Header | Shared `PageHeader`, `--type-page` (20/28 px, weight 600), `--space-4` / `--space-gutter` padding, and a full-width hairline. | Same treatment. |
| Grid | From 1024 px, use `minmax(0, 2fr) minmax(280px, 1fr)` with a `--space-5` gap. Summary spans the top and details span the bottom. | Summary, range chart, plan editor, parse report, risk field, then details. |
| Plan editor | `--space-6` / `--space-gutter` section padding. The textarea is 280 px tall with 12 px padding and `--type-body`. | The textarea is 192 px tall. Text remains 16 px to prevent focus zoom. |
| Risk field | In the editor section, with the `--hit-min` control height. | At least 44 px on touch devices, with 16 px text. |
| Summary | Four cells across at 1100 px, or five with a risk budget. Two columns below that width. Hairlines separate cells. | Two columns. |
| Range chart | The axis is 28 px tall. Rows use 44 px when the measured chart is narrower than 480 px and 32 px otherwise. Chart height grows with the row count. | The chart section is 280 px tall. Rows scroll below a fixed header and axis. |
| Details | A full-width section with `--space-6` / `--space-gutter` padding. The table scrolls inside its region when necessary. | The table scrolls inside the section. Keep the page itself within the viewport. |

The page uses one column below 1024 px. At a route-frame width of 1377 px, the `frame` container query puts the editor in the right column. The main column holds the summary, chart, and details and is capped at 1312 px, including the section padding around the 1280 px table. The editor starts at 280 px and uses the remaining width. The `tp-details` container query switches to stacked labels inside each plan row below 60rem. The existing `.workspace-content` handles page scrolling. Keep every valid row available, including lists of 40 or 50 plans.

Use a hairline ledger layout with `--surface-canvas` as the page ground, `--panel` and `--hairline-strong` for the input, `--text3` for table headings, and `--text` or `--text2` for body text. Sections use `--hairline-width` separators and `--space-6` / `--space-gutter` padding. At ≥601 px, the two-column editor has a vertical rule. Controls use `--radius-control`, `--focus-outline`, and `--focus-offset`. Fine pointers use a 32 px target and coarse pointers use 44 px. The shared Button supplies hover and busy states.

Use `--font-sans` for text and `--font-numeric` for figures. Body copy uses `--type-body`, section headings use `--text-lg` at weight 600, and the axis uses `--type-micro`. Summary values use `--type-display` (40 px) at 1100 px and `--text-2xl` below it. Apply `--dn` to risk and `--up` to reward so both market-colour conventions work. Keep text at full opacity.

The range chart uses the plan’s entry, stop and target values. Missing market data stays missing. A missing quote leaves the current price as `—` and the chart has no quote marker.

The chart stays ordered by descending R. Table headers control table sorting. Keep the risk field beside the editor. The `/plan` route lazy-loads `TradePlanPage` and uses `journalOwner` as the React key for account isolation. See [implementation differences](#implementation-differences) for the route placement and icon.

## Parsing

`parseTradePlan(text)` in `web/src/lib/tradePlan.ts` returns `{ rows, issues }`. Retain the original `raw` text and one-based `lineNumber`, counting blank lines. Rows contain valid deduplicated plans. Issues record the line, the symbol when recognized, the flag, the reason, and a previous line when applicable.

| Input | Design rule |
| --- | --- |
| Line shape | `SYMBOL ENTRY_LABEL PRICE SEP STOP_LABEL PRICE SEP TARGET_LABEL PRICE [SEP R PRICE]`. Field order is fixed. Whitespace may serve as the separator. |
| Normalization | Preserve the raw text, apply NFKC, normalize CRLF/CR to LF, convert nonbreaking spaces, and trim. Label matching is case-insensitive. |
| Symbol | `[A-Za-z][A-Za-z0-9.-]{0,19}`, uppercased. Examples include `AAPL` and `BRK.B`. Exchange qualifications and company names are outside the original grammar. |
| Entry labels | Neutral `Entry` / `入场`. Long `Buy`, `Long`, `买入`, `做多`. Short `Sell`, `Short`, `卖出`, `做空`. |
| Stop and target labels | Stop uses `SL`, `Stop`, `Stop Loss`, or `止损`. Target uses `TP`, `Target`, `Take Profit`, `止盈`, or `目标`. |
| Separators and numbers | An optional `:` or `=` may follow the label. Spaces, `/`, commas and semicolons separate fields. Prices use `\d+(?:\.\d+)?` with an optional `$` and must be finite and positive. See [implementation differences](#implementation-differences) for the broader grammar in use. |
| Optional R | A final `R 3.02`, `R:3.02`, or `R=3.02` supplies a finite nonnegative comparison value. A missing R is calculated without a warning. |
| Geometry | A valid long has `stop < entry < target`. A valid short has `target < entry < stop`. Equal prices, levels on the same side, or a conflicting direction invalidate the row. |
| Duplicates | The last recognized occurrence of a normalized symbol wins. An invalid last occurrence removes the earlier plan and reports the error. Blank lines and unrecognized symbols do not replace another plan. |

| Example | Result |
| --- | --- |
| `TXN Buy 277.06 / Stop 258.17 / Target 334.03, R 3.02` | Long. Calculated R is 3.015881… and displays as 3.02. |
| `AAPL Buy 100 Stop 95 Target 115` | Long, R 3.00. |
| `TSLA 做空 200 / 止损 210 / 目标 170，R 3.00` | Short, R 3.00, risk 5.0%, reward 15.0%. |
| `MSFT Entry 100 SL 95 TP 110` | Inferred long, R 2.00. |
| `ＡＤＩ　买入：１００／止损：９５／止盈：１１５，Ｒ：３．００` | Normalizes to ADI, long, R 3.00. |
| `BAD Buy 100 / Stop 105 / Target 110` | `invalid` with reason `geometry`. |
| `AAPL Buy 100 Stop 95 Target 115` followed by `aapl Buy 102 Stop 96 Target 120` | Second row wins, R 3.00, with a `duplicate` warning referring to the first row. |
| `IBM Buy 100 Stop 95 Target 115 R 2.80` | Calculated R 3.00 with an `rMismatch` warning. |
| `IBM Sell 100 Stop 95 Target 115` | `invalid` with reason `direction`. |

`rMismatch` and `duplicate` can occur together. `invalid.reason` is one of `format`, `price`, `geometry`, and `direction`. Missing quotes are independent of parser results. Compare unrounded values using `abs(computedR − suppliedR) > 0.05 + 1e-9`. Chart, sort and summary all use the calculated R.

The editor schedules parsing 150 ms after edits, holds it during IME composition, and resets the delay on `compositionend`. It preserves ordinary selection replacement on paste. If a paste at the end would join two nonempty lines, insert one LF between them. Report the number of effective symbols and list issues by their original line number. Error diagnosis is available in text and to assistive technology.

## Metrics

| Metric | Calculation and display |
| --- | --- |
| Direction | `d = +1` for long and `d = −1` for short. The price geometry determines the direction when omitted. |
| Risk and reward | `risk = abs(entry − stop)` and `reward = abs(target − entry)`. Calculate at input precision and display prices to two decimals. |
| Risk and reward percentages | `100 × risk / entry` and `100 × reward / entry`. The chart puts risk below zero and reward above it. Table values show one decimal place. |
| R | `reward / risk`. Display two decimals and use the original precision for sorting and thresholds. |
| Risk per trade | Optional positive finite USD amount with up to two decimals. Use a text input with `inputMode=decimal`. Invalid input hides the derived amounts and shows a field error. |
| Shares and notional | `floor(riskBudget / risk)` shares for either direction and `shares × entry` notional. A budget below one share displays zero shares and $0.00. |
| Total risk | `Σ(shares × risk)` across all valid plans, including invalidated plans, reached targets, and rows without quotes. |
| Formatting | Use `zh-CN` or `en-US` grouping. Prices and money use two decimals and shares use whole numbers. Use `—` for unavailable values. |

The state classifies the current quote relative to the plan. It records neither fills nor earlier crossings. Compute `q = d × 100 × (current − entry) / entry` and classify in this order.

| Condition | State |
| --- | --- |
| No finite positive quote | `unknown` |
| `q ≤ −riskPct` | `invalidated` |
| `q ≥ rewardPct` | `reached` |
| `q ≥ 0` | `triggered` |
| Otherwise | `waiting` |

## Range chart

| Geometry | Rule |
| --- | --- |
| Canvas | Plain SVG. Use `ResizeObserver` to measure the row region's content width `W`. Set `viewBox="0 0 W H"` and use the measured width and full content height. |
| Row | `H = N × rowHeight`, `cy = (i + 0.5) × rowHeight`. Use 32 px rows or 44 px in the narrow chart. |
| Gutters | Desktop left `L = 112`, right `G = 52`. Narrow chart `L = 96`, `G = 48`. The plot spans `[L, W − G]` and has width `P = W − L − G`. Symbol starts at zero and R right-aligns at `W`. |
| Shared scale | Set `a = max(riskPct)` and `b = max(rewardPct)` across all valid plans. Domain `[−a, +b]`. Map `x(v) = L + (v + a) / (a + b) × P`. Out-of-range quotes leave the shared domain intact. |
| Range | Risk runs from `x(−riskPct)` to `x(0)`. Reward ends at `x(rewardPct)`. Both rectangles are 8 px high with square corners. End ticks are 12 px high and 1 px wide. |
| Lines | One 1 px zero line through the axis and all rows, plus 1 px row separators. |
| Axis | Independently positioned above the rows. Label `−a`, `0`, and `+b`; add `−a/2` and `b/2` when `P ≥ 400`. Ticks are 4 px and labels 11 px. Format one decimal place and explicit signs, with `0%` at zero. |
| Collisions | Align edge labels inward and centre the others. Leave at least 8 px between labels. Keep zero first, endpoints second, and intermediate ticks last. |
| Current quote | Place an 8 × 8 diamond at `x(q), cy` with a 1.5 px border. A stale quote gets a hollow diamond and retains its observation time. Missing quotes get no marker. |
| Out-of-range quote | Use an outward 6 × 8 triangle at the edge and keep the actual `q` in the tooltip. A quote exactly at the endpoint still uses a diamond. |
| Row labels | Desktop symbol 12/16 px at weight 600, baseline `cy − 2`, with an 11 px state at `cy + 12`. Narrow chart symbol 13 px at `cy − 3` and state 12 px at `cy + 13`. Right-aligned R uses 13/18 px and weight 600 at `cy + 4`. Clip labels to `L − 8`. Keep the full text in the accessible label and tooltip. |

Waiting and triggered rows keep full-strength ranges on the page surface. Invalidated ranges use 0.4 fill opacity and a 6 px diagonal pattern at 45°. Their text, ticks and marker remain clear. A reached target uses a 16 × 2 px endpoint. Unknown rows show their full plan range. A stale state carries a stale quote indicator. The header includes a risk/reward/current legend and shows a separate quote status line only when quotes are pending, unavailable or stale.

Each row is a focusable `<g role="img" tabIndex={0} data-symbol={symbol}>` in descending R order. The outer SVG is a group labelled “Trade plan ranges”. Give each row an accessible label for symbol, direction, entry, stop, target, risk and reward percentages, R, quote, state and observation time. Hide decorative nodes from assistive technology. The tab order starts with the plan editor, then risk, any retry control, chart rows, the table scroll region, and the column headers. The status report never takes focus.

Hover, keyboard focus and tap use one HTML tooltip linked by `aria-describedby`. It shows symbol, direction, state, levels, risk and reward amounts and percentages, calculated R, the current quote and offset, and any available quote time. Include supplied R when it differs. Use a 280 px maximum width, 12 px padding, 1 px border, and 13/20 px text. Keep 8 px clearance from the row and the panel edge. Draw focus with an inset 2 px stroke around the row. Keep the chart static in all themes and motion settings. See [implementation differences](#implementation-differences) for tooltip placement.

## Details table

| Column | Minimum width | Format |
| --- | --- | --- |
| Symbol | 120 px | Left-aligned at weight 600. Direction, state and short parser warnings appear below it. |
| R | 64 px | Two decimals and weight 600. |
| Current | 96 px | Two decimals, or `—` when missing. Mark stale and pending quotes explicitly. |
| Entry, stop, target | 96 px each | Two decimals. |
| Risk %, reward % | 88 px each | One decimal, with text labels as well as `--dn` and `--up`. |
| Shares, notional | 88 and 120 px | Whole shares and two-decimal USD. Display these columns when the risk budget is valid. |

The design budgets 742 px for the base table and 950 px with amount columns. Use fixed table layout and an independently scrollable region when it cannot fit. Cell padding is 8 px vertically and 12 px horizontally. The scroll region has `role=region`, `tabIndex=0`, and an accessible name of “Trade plan details”. Keep the header and first column in the normal scroll flow.

Use shared Buttons in the headers. Enter and Space activate them. Only the current header has `aria-sort`. Default to descending R, sort a newly selected column ascending, and toggle the direction when reselecting one. Use raw numeric values and ASCII symbol ordering. Keep missing values last in either direction and break ties by symbol. Quote updates re-sort the table. Refresh restores the input and risk budget and resets sorting. An empty table shows the corresponding empty state without headers.

## Summary

| Metric | Rule |
| --- | --- |
| Setups | Count valid deduplicated rows. |
| Median R | Median of the calculated R values, displayed with two decimals. |
| Setups ≥2R | Count unrounded `computedR ≥ 2`. |
| Median risk % | Median risk percentage, displayed with one decimal place. |
| Total risk | Display the two-decimal total only with a valid risk budget. |

The median averages the two central values for an even number of rows. All valid plans contribute regardless of quote availability or state. With zero plans, counts are zero, medians show `—`, and a valid budget gives $0.00 total risk.

## Quotes and storage

| State | Behavior |
| --- | --- |
| Empty editor | Keep the editor, risk field and summary. The chart and table show “No plans”. Skip the quote request. |
| Parse errors | Render valid rows and list every offending line below the parse report. Mark the editor `aria-invalid` and link the list with `aria-describedby`. The polite live region announces the report. |
| All lines invalid | Show “No valid plans” in both data regions. Keep the original text. |
| Duplicate or R warning | Keep valid rows. List symbol, line and replacement or recalculation details with a short table marker. |
| Quote pending or unavailable | Show existing plans and any available prices. Missing quotes leave the row state unknown and omit the marker. A failed request exposes a 44 px retry button. |
| Quote stale | Keep the last observed price and its hollow marker. Show `asOf` when available. If it is absent, keep quote time unknown. |
| All plans invalidated | Keep the rows, summary and sort controls. Show the invalidated count separately from any quote status. |
| Invalid risk budget | Keep the original input and show a field error. Hide shares, notional, and total risk. |
| Local storage failure | Keep working data in memory and announce the failed save. |

`fetchQuoteSnapshot` returns `{ quotes, pending, retryAfterSeconds }`. Fetch the deduplicated set in groups of at most 50 when that set changes. Changes to sort, budget or levels do not refetch. The design planned one timer per batch for pending or stale quotes, with a 60-second default and 1-second floor. Failed reads use manual retry. The page uses no live subscription. See [implementation differences](#implementation-differences) for the current retry policy.

`KEYS.tradePlanText` and `KEYS.tradePlanRisk` belong to `OWNER_RESEARCH_DATA`. Use `readRaw` and `writeRaw` for the original strings. Quotes, sort state and derived rows are transient. A read failure starts with empty fields. Clearing research data removes the saved plan and risk budget for that account.

## Localized copy

Pass visible strings, dynamic templates, tooltips, errors and accessible labels through `ui(zh, en)`. Keep symbol codes and pasted input as entered. Quote times use the UI language, local date, 24-hour time with seconds, and a time-zone abbreviation. The machine-readable timestamp stays in `time.dateTime`.

| Use | Simplified Chinese | English |
| --- | --- | --- |
| Page | 交易计划 | Trade plan |
| Editor | 计划文本 | Plan text |
| Risk field | 每笔风险 $ / 选填 | Risk per trade $ / Optional |
| Risk validation | 输入大于 0 的金额，最多两位小数 | Enter an amount above 0 with up to two decimal places |
| Storage error | 本机保存失败，刷新后可能丢失 | Local save failed; changes may be lost on refresh |
| Count / warnings | {n} 条 / {n} 条提示 | {n} setups / {n} warnings |
| Parse summary / list | {n} 条，第 {lines} 行无法识别 / 解析问题 | {n} setups; unrecognized lines: {lines} / Parse issues |
| Format / price | 第 {line} 行：格式无法识别 / 第 {line} 行：价格须大于 0 | Line {line}: unrecognized format / Line {line}: prices must be above 0 |
| Geometry / direction | 第 {line} 行：止损和止盈须在入场价两侧 / 第 {line} 行：方向与价格位置不符 | Line {line}: stop and target must be on opposite sides of entry / Line {line}: direction conflicts with price levels |
| Duplicate / mismatch | 重复代码 / R 不符 | Duplicate symbol / R mismatch |
| Sections and legend | 区间图 / 明细 / 风险 / 盈利 / 现价 | Ranges / Details / Risk / Reward / Current |
| Chart / table region | 交易计划区间图 / 交易计划明细 | Trade plan ranges / Trade plan details |
| Summary | 条数 / R 中位数 / ≥2R 条数 / 风险% 中位数 / 总风险金额 | Setups / Median R / Setups ≥2R / Median risk % / Total risk amount |
| Table columns | 代码 / R / 现价 / 入场 / 止损 / 止盈 / 风险% / 盈利% / 股数 / 名义金额 | Symbol / R / Current / Entry / Stop / Target / Risk % / Reward % / Shares / Notional |
| Direction / empty states | 做多 / 做空 / 暂无计划 / 暂无有效计划 | Long / Short / No plans / No valid plans |
| Plan states | 待触发 / 已触发 / 失效 / 已达 / 状态未知 | Waiting / Triggered / Invalidated / Target reached / Unknown |
| Quote states | 行情待更新 / 行情已过期 / 行情不可用 / 重试行情 | Quote pending / Quote stale / Quote unavailable / Retry quotes |
| Invalidated count | {n} 条计划失效 | {n} plans invalidated |
| Tooltip fields | 风险金额 / 盈利金额 / 原文 R / 重算 R / 现价偏移 / 报价时间 / 报价时间未知 | Risk amount / Reward amount / Supplied R / Calculated R / Current offset / Quote time / Quote time unknown |
| Sort labels | 按{column}升序 / 按{column}降序 | Sort {column} ascending / Sort {column} descending |

The duplicate warning identifies the replaced line. The R warning provides both supplied and calculated values. Use localized lists such as `3、5` and `3, 5` for unrecognized lines. Quote summaries count pending, stale, or unavailable symbols.

## Acceptance fixtures

| Check | Expected behavior |
| --- | --- |
| Parser unit tests | The 26-row fixture uses 26 unique symbols. Calculated R stays within 0.01 of supplied R. Cover blank lines, English labels, short setups, malformed prices, zero risk, duplicate replacement, direction conflicts, and the 0.05 R tolerance boundary. |
| Chart and sorting | Two consecutive pastes produce 26 summary rows and 26 chart rows. The chart stays in descending calculated R, with LLY first at 5.24. Sorting the table by risk percent leaves chart order intact. |
| Persistence | Reload restores text and risk. Clearing risk hides amount columns. Account switches and research-data clearing discard the previous account's edit state. |
| Quotes | One request covers 26 symbols. TXN at 250.00 is invalidated. Quotes equal to entry are triggered. A short with entry 200, stop 210, target 170 and quote 215 is invalidated. |
| Layout | Compare the fixture at 1280 × 900 in light and dark, and 430 × 900 in light. The page and chart fit at phone width. The table may scroll horizontally. Switching market colours preserves the meaning of both ranges. |
| Accessibility | Tab reaches the input, chart rows and table controls. Escape dismisses the tooltip. Both languages and colour conventions retain textual state labels. |

| Symbol and line | Risk | Reward | Calculated R | Supplied R |
| --- | ---: | ---: | ---: | ---: |
| TXN, 1 | 18.89 | 56.97 | 3.015881… | 3.02 |
| ADI, 2 | 19.02 | 55.52 | 2.919033… | 2.92 |
| MSFT, 3 | 31.85 | 47.66 | 1.496389… | 1.50 |
| PLTR, 4 | 4.93 | 25.15 | 5.101420… | 5.10 |
| GME, 11 | 1.35 | 5.25 | 3.888889… | 3.89 |
| LLY, 13 | 21.22 | 111.09 | 5.235156… | 5.23 |

The 26-row fixture has a shared domain of −12.1455408% to +22.7765727%, a median R of 2.83, a median risk of 4.4%, and 19 setups at or above 2R. Rounding the calculated values gives LLY 5.24, XLE 2.11, and XLP 2.38. Each is within 0.01 of the supplied R. The unit fixture lives in `tests/unit/trade-plan.test.js` and the browser flow in `tests/trade-plan.spec.js`.

## Implementation differences

| Area | Current implementation |
| --- | --- |
| Parser | Accepts grouped numbers such as `1,210.12`, trailing text after the number, ordinal prefixes such as `1.`, and `、。` separators. Uses `/^[A-Za-z][A-Za-z0-9.!-]{0,9}$/` for symbols and reads unlabeled `NVDA 120 110 150 3` positionally. |
| Route | Follows `/markets` and uses the `Ruler` icon. The page is keyed by `journalOwner`. |
| Quote refresh | Requests batches of 50 once after the symbol set changes. Pending results get at most one automatic retry. Further retries use the button. |
| Account isolation and persistence | The page remounts on `journalOwner` changes and reads storage on mount. Text and risk writes happen on input. |
| Tooltip | Anchored 8 px below the row and aligned to the left of the panel. Uses `pointer-events: none` and closes on Escape, row exit, or blur. |
| Axis collisions | Estimates label width at 6.5 px per character. |
| Narrow charts | Switch at a measured chart width below 480 px. A hollow marker, tooltip and table identify stale quotes when the row label has limited space. |
| Short validation | The unit suite tests short invalidation. The browser case asserts TXN invalidation at 250 and one batched quote request. |
