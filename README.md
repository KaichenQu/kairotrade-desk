# KairoTrade

[简体中文](README.zh-CN.md)

KairoTrade is a market research workspace with interactive price charts, research chat, trade planning, and a private trading journal. The web app supports English and Chinese. A standalone terminal client runs on macOS and Linux.

## Quick start

Install Go 1.26 or later and Node 22. The Go module pins toolchain 1.27.4, which Go can download automatically. Run these commands at the root of a clean clone.

```sh
npm ci
npm --prefix web ci
cp .env.example .env
sh scripts/go.sh build ./...
npm run dev
```

Open http://127.0.0.1:5174. The Go API listens on http://127.0.0.1:3000. With the template's empty values, features that require external accounts or credentials remain unavailable. Trade planning and other local workflows can be explored from the web app. To serve a single production build, run `npm run build` and `npm start`.

## Self-hosting

Use [the environment template](.env.example) for supported settings. Keep server credentials on the API host and build variables in the frontend environment.

| Feature | Settings |
| --- | --- |
| Separate web and API hosts | Set `PUBLIC_APP_URL`, `PUBLIC_API_URL`, and `CORS_ORIGINS` on the API and `VITE_API_BASE_URL` when building the web app. |
| Accounts and database | Set `SUPABASE_URL`, `SUPABASE_PUBLISHABLE_KEY` (or `SUPABASE_ANON_KEY`), and the server-only `SUPABASE_SERVICE_ROLE_KEY`. Apply every numbered migration in `supabase/migrations/` in order before serving users. On a fresh project, export `SUPABASE_DB_URL` and run `python3 scripts/migrate.py --from-version 1` with Docker available. |
| Research and shared state | Set `DEEPSEEK_API_KEY` for the default research model and `REDIS_URL` for shared caches and coordination. |
| Intraday data | Set `TV_SERVICE_URL` to your own service implementing the [feed interface](docs/feed-interface.md). |
| Owner features and note sync | Set `OWNER_USER_ID` or `OWNER_EMAIL`. Configure the `R2_*` credentials for note storage and set `VAULT_DIR` to a private directory outside the checkout for file sync. |

For file sync, put the notes under `Daily/Trades` or `Categories 分类/Quant` inside `VAULT_DIR`.
Run `npm run notes:sync -- --dry-run` with `OWNER_USER_ID` to preview the import.

[Deployment](docs/DEPLOY.md) · [Terminal client](docs/cli.md) · [Contributing and tests](CONTRIBUTING.md) · [Security reporting](SECURITY.md)

## Licence

Copyright (C) 2026 KairoTrade contributors

KairoTrade source is available under [GNU AGPL-3.0-only](LICENSE). Third-party components retain their own terms. See [third-party notices](THIRD_PARTY_NOTICES.md).
