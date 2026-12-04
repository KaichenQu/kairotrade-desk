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

Keep copy short and actionable. Missing values stay missing in charts and cards. Use the server-side owner check for owner features. Machine-only routes must reject missing credentials and compare configured tokens in constant time.

Use `type(scope): summary` commit subjects, stage only related changes, and link the issue from the pull request. Report the tests you ran.

A change that makes a sentence in this file, a README or `docs/` untrue corrects that sentence in the same change.

## Language

English is the default, Chinese the second language. Every string a person reads exists in both.

| Side | How |
| --- | --- |
| Web copy | `ui(zh, en)` from `web/src/i18n.ts`, or the `text(zh, en)` prop a component receives |
| API copy | `lang.Text(zh, en)` on a `core.Language` (`internal/core/language.go`) |
| Which language a request gets | `core.RequestLanguage`: a `lang` field in the body, then a `lang` query parameter, then the first `Accept-Language` tag, then English |
| How the web says it | `Accept-Language` on every API call (`web/src/lib/apiOrigin.ts`); an `EventSource` cannot set headers, so a stream that carries text puts `lang` in its URL and reconnects when the language changes |

- A cache that stores text keys its entries by language.
- The web formats a number by what the series is (its id), never by parsing a unit string the API sent.
- `/api/news` says whether a title was translated (`translation_status`, with the original beside it), so the web never guesses.

## Names and links

The product names no data provider and no model vendor, and opens no other website. Text that arrives from outside passes through `web/src/lib/vendorNeutral.ts` before it is shown:

| Function | For | Removes |
| --- | --- | --- |
| `withoutAttribution` | Body text: headlines, summaries, answers, quotes | Links, `(Source: …)` notes, and an outlet's credit at the edge of a line. A regulator or company named in the story stays. |
| `neutralLabel` | Source labels: authors, agent names, status lines | Every provider name; the caller passes the fallback label |

A name or a link stays only where the person asked for it or a licence requires it: connecting a broker, paying, signing in, the presets for a personal model key, licence notices (the chart library, a strategy's author and licence), and links to this project.

## Guards

Each rule above has a test that fails when it is broken. A new exception goes into that test's allowlist as the exact value, in the same change.

| Guard | Fails on |
| --- | --- |
| `tests/unit/i18n.test.js` | Chinese text in `web/src`, `web/public` or `web/index.html` outside a bilingual call; an allowlist entry nothing uses |
| `TestUserCopyIsBilingual` in `internal/core/user_copy_test.go` | Go copy with one language missing |
| `tests/unit/source-presentation.test.js` | A provider name in web copy; an outbound link outside the allowed actions |
| `marketProviderName` in `internal/market/data_sources_test.go` | A provider name in an API response |
| `cmd/kairotrade/model_identity_test.go`, `tests/unit/public-model-ids.test.js` | A vendor's model id or name in an API payload or the web source |
| `scripts/check-bundle-vendors.mjs web/dist` | A vendor name or URL in the built bundle, apart from the two personal-key preset URLs |
| `TestKnowledgePromptsWithoutAttribution` in `internal/ai/knowledge_test.go` | An attribution heading in a prompt built from `knowledge/` |
| `tests/unit/publication_test.py` | A tracked environment file, a credential-shaped string, a user path, a real address or email anywhere in the tree; a workflow that reads repository secrets or runs off GitHub-hosted runners |
