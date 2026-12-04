# Contributing

| Path | Contents |
| --- | --- |
| `cmd/`, `internal/` | Go API, terminal client, and maintenance commands |
| `web/` | React and Vite frontend, with its own lockfile |
| `tests/` | Node, Python, Playwright, and SQL tests |
| `supabase/migrations/` | Database migrations |
| `knowledge/` | Research reference material loaded by the API |

Install the prerequisites in [Quick start](README.md#quick-start). Each worktree needs its own root and web dependencies. You can symlink the two `node_modules` directories from a local checkout. Stage files by name to avoid committing the symlinks. If Go is outside `PATH`, set `KAIRO_GO` to its executable. Choose a free `KAIRO_TEST_PORT` for each concurrent Playwright run.

## Verification

```sh
sh scripts/go.sh vet ./...
sh scripts/go.sh test -race ./internal/...
npm run test:unit
npm --prefix web exec -- tsc --noEmit -p web
npx playwright install chromium
npm run test:smoke
```

Use `npm run test:e2e:full -- --project=chromium` for broader Vite tests with intercepted API fixtures. Pull requests, including forks, run verification on GitHub-hosted runners. Pull requests and main pushes use read-only repository access, with no release artifacts or deployment credentials. Keep the public repository detached from self-hosted runners.

## Product conventions

English is the default. Write every UI string in both languages through `ui(zh, en)` or the component's `text(zh, en)` prop. Keep copy short and actionable. Keep model vendor names out of the interface. Missing values stay missing in charts and cards. Use the server-side owner check for owner features. Machine-only routes must reject missing credentials and compare configured tokens in constant time.

Use `type(scope): summary` commit subjects, stage only related changes, and link the issue from the pull request. Report the tests you ran.
