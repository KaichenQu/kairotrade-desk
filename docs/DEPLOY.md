# Deployment

Build the frontend with Node 22 and the Go server with Go 1.26 or later. The module pins Go 1.27.4.

```sh
npm ci
npm --prefix web ci
npm run build
npm start
```

For a single deployment, the Go server serves `web/dist` and the API from the same origin. In a split deployment, build the frontend with
`VITE_API_BASE_URL=https://api.example.com` and configure the API with
`PUBLIC_APP_URL=https://app.example.com`, `PUBLIC_API_URL=https://api.example.com`, and
`CORS_ORIGINS=https://app.example.com`. Configure HTTPS on both origins and use the same registrable domain for browser flows that rely on cookies.

## Server configuration

| Feature | Settings |
| --- | --- |
| Sign-in | `SUPABASE_URL`, `SUPABASE_PUBLISHABLE_KEY` or `SUPABASE_ANON_KEY`, and your project's enabled login methods. Register the exact app URLs ending in `/auth/callback` and `/auth/callback?recovery=1` when using password recovery. |
| Private database operations | `SUPABASE_SERVICE_ROLE_KEY` on the Go host. Apply every numbered migration in `supabase/migrations/` in order. |
| Research | `DEEPSEEK_API_KEY` for the default model and `REDIS_URL` for shared state. |
| Intraday market data | `TV_SERVICE_URL` points to a service that implements the [feed interface](feed-interface.md). |
| Notes | Configure the `R2_*` variables. File import additionally requires `VAULT_DIR` outside the checkout and `OWNER_USER_ID` or `OWNER_EMAIL`. |
| Telegram scan alerts | Configure `TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID`. Set `TELEGRAM_LANG` to `en` (default) or `zh`. |
| Host and port | Bind the API to `HOST=127.0.0.1` behind a TLS proxy on the same host. The default `PORT` is 3000. |

Use [.env.example](../.env.example) as a key reference. Keep the server environment on the host and the
`VITE_*` settings in the build environment. Build settings are public.

## Health and verification

`/healthz` checks that the process is serving requests. `/readyz` reports dependency states.
`/api/config` reports public authentication configuration. A new database can be prepared with
`SUPABASE_DB_URL` and `python3 scripts/migrate.py --from-version 1`; the script runs a disposable
database client in Docker. On an existing installation, use the first unapplied version.

When a market feed is unavailable, eligible daily history can still use the daily fallback. Intraday prices and live streams stay unavailable until data arrives.

The GitHub workflow verifies pull requests and pushes to `main` on GitHub-hosted runners.

[Frontend deployment](frontend-deployment.md) · [Recovery backups](backup.md) · [Contributor checks](../CONTRIBUTING.md)
