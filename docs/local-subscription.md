# Model connections

Each signed-in account selects the site model (`kairo-low`), a personal API key or a local subscription.
Personal connections work for text chat and agent research without consuming site Kits,
daily questions or welcome questions. A failed personal request never falls back to `kairo-low`.

## Site plans

| Plan | Monthly price | Chat backstop after migration 022 | Automated analysis |
|---|---:|---:|---|
| Basic | CNY 0 | 10/day | `kairo-low` |
| Pro | CNY 50 | 100/day | `kairo-high` when the paid run is complete |
| Max | CNY 200 | 200/day | `kairo-high` when the paid run is complete |

Site chat, research and screenshots use `kairo-low` for every plan. Max also includes 20 calls to `kairo-high` per UTC day.
The API reports the limits enforced by SQL, including older limits before migration 022.
The plans dialog labels the allowances Basic, 10x Basic and 20x Basic.

`STRATEGY_IMPORT_MODEL` selects the strategy import model; empty uses the paid commenter’s `ANTHROPIC_MODEL` default.

Both the API server and scan CLI enable paid commentary when its key and tariff are configured.
An unset key or unpriced model override leaves the paid tier absent. Pro/Max receive the free
comments with `kairo-low` whenever the paid run is incomplete, including partial failures and
budget stops. A response uses one comment tier for every row. Personal API and local-subscription
connections keep the user's chosen settings.

## Connections

| Connection | Website and iPhone | Local workspace | Billing |
|---|---|---|---|
| `kairo-low` (site model) | Available | Available | Existing site quota and Kits |
| Personal API | Available | Available | The user's provider account |
| Local OAuth subscription | Unavailable | Separate official OAuth connection | The connected user's eligible plan |
| Local CLI subscription | Unavailable | Official installed CLI, explicitly connected | The signed-in CLI subscription |
| Other subscriptions | Unavailable | No subscription adapter | Use an approved standard API instead |

The hosted API accepts only approved official HTTPS endpoints. Redirects and arbitrary hosts
are rejected. Custom or local model addresses require development mode. Regional presets use
separate credentials; supported workspace domains may be entered as a custom address.
Chat memberships and coding-plan credentials are not interchangeable with standard API keys.

## API connection identifiers

| Connection | Browser provider id | Pre-rename input accepted by the server |
|---|---|---|
| Site | `server` or omitted | `server` or omitted |
| Advanced | `kairo-high` | `grok` |
| Local browser subscription | `local-browser` | `codex` |
| Local client subscription | `local-client` | `claude` |
| Personal API | `byok` | `byok` |

The server translates provider ids at the chat/research boundary. A top-level `model` hint
is ignored. Personal API settings use `llm.model`. The browser maps saved choices
to their public identifiers and writes those identifiers on the next save. Compatibility aliases are temporary;
responses and new browser requests use the public ids.

## Personal API

Open Settings > Model, select a provider and fill its base URL, model and API key.
Saving a complete configuration selects Personal API. Select the site model to return to
`kairo-low`. The research composer also exposes the active connection.

Keys remain in account-scoped browser session storage and are cleared on account changes
and sign-out. Each request sends the selected key over the app's API connection; the backend
forwards it to the approved provider without saving it in the account database or site cache.
Provider error details are masked. A missing key, interrupted stream or rejected model
ends the personal request without using site credit. Provider charges can still apply.

## Local setup

The [standalone terminal client](cli.md) runs the same research and local model
adapters without starting the web stack. Its private OS profiles and authorization
are separate from website accounts. The instructions below apply to the web UI.

1. Start the local API and frontend with `KAIRO_LOCAL_SUBSCRIPTIONS=true HOST=127.0.0.1 npm run dev`.
2. Sign in to KairoTrade using the existing local authentication configuration.
3. Open Settings > Model and explicitly connect the desired local subscription.
4. Select that connection for chat or research.

The server requires development mode, a loopback listener, direct loopback requests and
trusted local origins. The frontend normally runs at `http://127.0.0.1:5174`, with the API
and OAuth callback at `http://127.0.0.1:3000`. Local login callbacks must already be allowed.
Keep `PUBLIC_APP_URL`, `PUBLIC_API_URL` and `CORS_ORIGINS` consistent with these origins
when overriding them. Anonymous preview cannot connect or run subscriptions.

## OAuth subscription

Connect opens the official consent screen using KairoTrade's own application registration.
It does not copy another client's credentials or browser credentials. OAuth uses expiring
single-use state, S256 PKCE, nonce and signed ID-token validation.

The server retains credentials in ignored `data/local-model/`, with owner-scoped filenames,
private directories and owner-only credential files. Tokens never reach the frontend or
research payload. The directory is excluded from Git, container build contexts and frontend
uploads. Disconnect cancels that owner's requests, clears pending sign-ins and removes local
credentials. The UI reports when remote revocation cannot be confirmed.

## CLI subscription

Install the supported official subscription CLI and complete its first-party sign-in in the
terminal. Connect verifies its structured authentication status. API-key and proxy
authentication are rejected. KairoTrade neither copies nor returns CLI tokens and does not
log the account metadata.

The service binds the CLI to one KairoTrade account for its process lifetime. Other accounts
cannot claim, use or disconnect that binding. A hash of the CLI account identity is checked
again before each request; changing the CLI login requires an explicit reconnection. Restarting
the local service clears the binding. Disconnect cancels the running request and clears the
binding without signing the user out of the CLI.

Each inference runs in a disposable private directory with a minimal environment, no inherited
provider API credentials, no user configuration, no hooks, no browser integration, no tools or
MCP servers, and no saved transcript. Prompts use stdin and a temporary owner-only system
file instead of command arguments. Requests have time and output bounds and require a final
successful CLI result. Official managed CLI policies still apply.

## Verification

Provider fixtures cover complete and interrupted BYOK streams, site-credit exclusion,
approved destinations, OAuth validation and refresh, local-only guards, account ownership,
CLI identity changes, API-auth rejection and cancellation. Browser fixtures cover model
selection, connection flows, account switching and missing-key failures.

No real subscription inference is part of automated verification. A successful connection
check does not prove account eligibility, remaining quota or provider availability. Providers
control plan limits. Hosted subscription relay and remote access to a user's computer are
not implemented.
