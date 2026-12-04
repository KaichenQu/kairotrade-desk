# Frontend deployment

| Component | Location |
| --- | --- |
| React static application | Vercel · `https://app.example.com` |
| Persistent Go API | `https://api.example.com` |
| Project root | Repository root |
| Framework | Vite |
| Installation | `npm --prefix web ci` |
| Build | `npm --prefix web run build` |
| Output | `web/dist` |

## Build configuration

Set `VITE_API_BASE_URL=https://api.example.com` in the Vercel production environment before building. This value is public and contains only the API origin. Rebuild the frontend whenever the API origin changes.

Without an API origin, requests use same-origin `/api` paths, preserving the local Vite proxy. `VITE_API_BASE` remains a legacy fallback. HTTPS origins are required in production; credentials, URL paths, queries and fragments are rejected. Development builds also permit HTTP loopback origins.

The Vercel upload allowlist includes the web application and deployment configuration. The allowlist excludes environment files, dependencies, generated output, tests and backend files. Configure secrets on the Go host; never put service-role keys, model keys or broker credentials in Vite variables.

## API transport

All application requests use the shared `apiURL` / `fetchWithAuth` boundary. Authenticated calls attach the current Supabase access token only after validating the API destination. Redirected API responses fail rather than forwarding a request to another origin. Runtime authentication configuration uses `/api/config` without a bearer token or cookies.

Broker connection requests retain `credentials: include` because OAuth callbacks verify server-issued session and binding cookies. The backend must allow the exact frontend origin and credentialed CORS. Use HTTPS origins under the same registrable domain, as in `app.example.com` and `api.example.com`.

Streaming analysis, live events and image uploads go directly to the Go origin. The browser connects to the configured API origin. The frontend host serves static assets. The browser EventSource API cannot set an Authorization header, so the client first calls `POST /api/live/ticket` with the bearer token and opens `/api/live` with the returned single-use ticket, valid for 30 seconds; the access token never appears in the stream URL.

| Endpoint | Response contract |
|---|---|
| `POST /api/research/run` | Body `lang=en` also selects English `error` copy for `MODEL_UNCONFIGURED`, `MODEL_REQUEST_REJECTED`, `MODEL_AUTH_FAILED`, `MODEL_PROVIDER_BALANCE`, `MODEL_ACCESS_DENIED`, `MODEL_NOT_FOUND`, `MODEL_RATE_LIMITED`, `MODEL_UPSTREAM_ERROR`, `UPSTREAM_UNAVAILABLE`, `RESEARCH_TIMEOUT`, `CREDITS_UNAVAILABLE` and `ACCOUNTING_PENDING`. Stable codes stay unchanged; display `error` when no code mapping exists. `/api/chat` and `/api/translate` accept the same body selector for `MODEL_UNCONFIGURED` copy (Chat / Translation). Chat also returns vendor-neutral `METERED_MODEL_REQUIRED` copy in both languages. |
| `GET /api/research/capabilities?lang=en` | `connections[].detail`, present only when the configured market-data service is unavailable, uses English; `lang=zh` or an absent `lang` preserves Chinese. Model configuration, connections, image inputs and available local/server providers remain; `agents` and `team` are omitted. |
| `GET /api/disclosures?lang=en` (also the owner POST refresh) | `insights.cards[]` titles, values and details, `insights.tickers[].interpretation` (absent for off-exchange), `insights.sources[].label` and `insights.window.sourcePeriod` use English. Omit `lang` or use `zh` for Chinese. Numeric evidence, source URLs and shared caches are unchanged. |
| `GET /api/credits` | `dailyFreeQuestionsLimit` is 10 after migration 022 and 5 on schemas 016–021. The API accepts both SQL limits and echoes the enforced value, with `freeQuestionsRemaining` bounded by it. `freeResetAt` is the next RFC 3339 UTC midnight. Welcome questions remain 100. The legacy Los Angeles-day fixed allowance is exposed as `freeModelRemaining`; its SQL field remains internal. |
| `GET /api/local-model/status` | A 200 response with a nonempty `reason` includes `code`: `LOCAL_SIGN_IN_REQUIRED` when the subscription needs sign-in, or `LOCAL_STORAGE_UNAVAILABLE` when credentials cannot be read safely (`available: true`, `connected: false`, preserving the reconnect action). A connected response has an empty `reason` and no `code`. `AUTH_REQUIRED` remains exclusive to unauthenticated HTTP 401 paths. Existing non-200 codes remain unchanged. |

Catalog, disclosure and research-run language selectors use `zh` / `en`. Unsupported language values return 400; an omitted or empty value defaults to Chinese. Disclosure language selection covers generated insights, not raw source records or dataset status messages.

## Authentication redirects

| Flow | Redirect |
| --- | --- |
| Supabase browser authentication | `https://app.example.com/auth/callback` |
| Broker OAuth | API callback paths configured on the persistent Go service |
| Capacitor authentication | Existing `priceaction://auth-callback` application scheme |

Supabase project URL, public key and allowed login methods load from the API at startup. Provider consoles still require their actual client configuration and the correct redirect allowlist. Pin deployments to revisions you have verified. For previews, register the preview API CORS origin and authentication redirect explicitly. Keep production credentials on the API host.

## Verification

Run the frontend build and the API-origin browser suite with mocked upstreams. Confirm direct `/login`, `/research`, `/connections`, `/desk` and `/auth/callback` navigation renders the SPA; `/agents` redirects to `/`; `/api` paths are excluded from the SPA rewrite. Verify a streamed answer arrives incrementally and an image request larger than 4.5 MiB goes to the API host.

Run `node tests/vercel-upload-manifest.mjs /path/to/installed/vercel` before publishing to verify the actual CLI upload collector without authentication or upload. The manifest must include `web/package-lock.json`, application source and `vercel.json`; environment files and backend paths must be absent. Directory allowlist and exclusion rules omit trailing slashes because the CLI tests directory names before traversal. Vercel CLI 64.5.0 collected 331 allowed files in the verified repository state.

## Release identification and rollback

Every build writes `/version.json` (`{ "sha", "builtAt" }`, served `no-cache`) and embeds the same SHA as `__APP_SHA__`, shown in Settings > About. The SHA comes from `VERCEL_GIT_COMMIT_SHA`, then `GITHUB_SHA`, and is `dev` for local builds.

```
curl -s https://app.example.com/version.json
```

Roll the frontend back with `vercel rollback <deployment-url>` (or `vercel promote <deployment-url>` to move a known-good deployment to production). Roll back the API as well when the release changed the API contract required by the frontend.

Hashed files under `/assets/` are immutable and a missing one returns 404 (no SPA fallback). A tab that still references a removed chunk reloads once per release and then shows the "This page failed to load" card.

```
curl -s -o /dev/null -w "%{http_code}\n" https://app.example.com/assets/missing.js          # 404
curl -sI https://app.example.com/assets/<real-file>.js | grep -i cache-control              # ... immutable
```

Configuration follows the [Vercel project configuration reference](https://vercel.com/docs/project-configuration/vercel-json) and [deployment ignore reference](https://vercel.com/docs/deployments/vercel-ignore).

## Monetization contract

| Endpoint | Contract |
|---|---|
| `GET /api/credits` | Adds `plan` (`free`, `pro`, `max`), `planExpiresAt` (RFC3339 or null), `planFlashRemaining`/`planFlashLimit` (100 for Pro, 200 for Max after migration 022, otherwise 0; legacy SQL limits remain valid), `planStrongRemaining`/`planStrongLimit` (20 for Max, otherwise 0). Plan counters share `freeResetAt` at UTC midnight. Schema 016 yields Basic with zero plan limits. |
| `POST /api/redeem` | Authenticated `{code, lang?}` (`lang` is `zh` or `en`; omitted/empty means `zh`); 200 `{kind, kitsAdded, plan, planExpiresAt, credits}` with the same credits shape as GET. `kitsAdded` is an integer number of Kits (1 yuan = 100 Kits): ¥10→1000, ¥100→10000, plan codes→0; never units or legacy pips. 400 `REDEEM_INVALID`, 409 `REDEEM_USED` or `REDEEM_NOT_APPLICABLE` (active Max + Pro code; code stays unused), 429 `REDEEM_RATE_LIMITED` after ten attempts/minute/user/process. `REDEEM_*` error copy follows `lang`; invalid language values return 400 `REDEEM_INVALID`. Trim and uppercase; accept `KT-XXXX-XXXX-XXXX` with or without dashes, Crockford alphabet with O→0 and I/L→1. |
| `GET /api/packs` | Adds `afdianUrl` (empty if unset) and `plans`: `{id:"pro",priceCny:50,period:"month",dailyFlash:100}`, `{id:"max",priceCny:200,period:"month",dailyFlash:200,dailyStrong:20}`. |
| `POST /api/admin/redemption-codes` | `X-Admin-Token` authentication, `{kind,count}` with 1–500 codes. Kinds: `kits_10`, `kits_100`, `pro_month`, `max_month`. 200 `{codes:[...]}` displays codes once; absent/wrong token returns 404. No user session required. Never log plaintext codes. |
| `GET /api/research/capabilities` | `serverProviders` is `[]` when the advanced option is unconfigured. With `XAI_API_KEY` set it contains `{id:"kairo-high",name:"kairo-high",available:true,requiresPlan:"max"}`. The frontend hides the advanced option without this entry; server-side plan/quota gates apply independently. |
| `POST /api/research/run`, `POST /api/chat` | `provider:"grok"` uses server xAI credentials, requires active Max, and consumes one of 20 daily Strong calls with no Kits charge. 403 `PLAN_REQUIRED`; 429 `PLAN_QUOTA_EXHAUSTED` with RFC3339 `resetAt` at next UTC midnight; 503 `UPSTREAM_UNAVAILABLE` when xAI is unconfigured. HTTP 400 `PROMPT_TOO_LARGE` rejects marshalled user input over 64 KiB before reserving quota (messages, question, attachments and client-provided context). Server system prompts and collected evidence are excluded; Both options retain the same static prompt prefix, followed by their `kairo-low`/`kairo-high` identity instructions. Anonymous requests return 401 `AUTH_REQUIRED`. Neutral zh/en error copy; error SSE includes `requestId`. Only the first content token consumes quota; reasoning-only failures refund it. BYOK configuration cannot accompany Grok. |
| `POST /api/afdian/webhook` | Server-only callback; no user JWT. Confirmed deliveries and definitive missing/unpaid orders return `{ec:200,em:""}`; transient confirmation failures record `unconfirmed` and return 503 for retry. Exact order ID/status must be confirmed with the signed Afdian query API before any grant. An empty `AFDIAN_PLAN_MAP` selects code-only mode with no direct grants. Direct mode requires a nonempty map and no codes in automatic replies. Duplicate order IDs grant once; unverified/unmatched emails, unknown plans and multi-unit/month quantities grant nothing. 1 MiB body cap; 30 posts/minute/IP/process (429); storage failures return 503 for retry. |
