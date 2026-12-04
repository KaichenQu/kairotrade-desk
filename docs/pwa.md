# Home-screen app

## Installation

1. Open `https://app.example.com` in iPhone Safari.
2. Choose Share > Add to Home Screen.
3. Keep Open as Web App enabled when Safari offers it, then add KairoTrade.

The installed web app opens in its own window and uses the home-screen icon. It supports iPhone safe areas, landscape charts and readable form controls.

## Network and updates

| Area | Behavior |
|---|---|
| Prices, account data, research and broker connections | Require a network connection. Missing prices stay blank. |
| Service-worker cache | Installation requires the public reconnect page and its script in `kairo-offline-v3`. The worker also attempts to cache the pinned `motion.css` and `motion.js` in `kairo-motion-kit-0.1.0`. |
| Navigation during a network failure | Reconnect page at the original destination; retry reloads that destination |
| `/offline.js` and the two `/kit/0.1.0/` assets | Fetched from the network with a cached fallback on network failure |
| API calls, login routes, auth callbacks, other assets and mutations | Bypass service-worker offline handling |
| Successful pages and server error responses | Returned from the network without service-worker caching |
| Update activation | New worker may activate; no forced page reload or loss of unsent text |
| New frontend releases | The next page load requests the current frontend from its host. |

The worker never copies tokens, API responses, account pages or research into Cache Storage.
Existing account-scoped browser storage remains unchanged. Increment the worker cache version
when changing offline content; activation deletes only older `kairo-offline-*` caches.
Vercel serves the worker and manifest with revalidation headers.

## Authentication

Home-screen mode uses the same HTTPS OAuth callbacks and S256 PKCE as the website.
Browser tests cover callback selection with mock services. Verify consent, return navigation
and broker authorization on an iPhone for each deployed configuration.

## Verification

`tests/pwa.spec.js` builds production assets in an isolated temporary directory with env-file
loading disabled. It runs a real worker against a local fixture server, verifies offline/reconnect,
cache isolation, non-disruptive updates, manifest/icon dimensions and simulated iPhone layout.
`tests/unit/pwa-worker.test.js` checks auth/API exclusions and public-only cache installation.

Installation behavior follows [Apple's Safari instructions](https://support.apple.com/guide/iphone/iphea86e5236/ios)
and [WebKit's home-screen app guidance](https://webkit.org/blog/17333/webkit-features-in-safari-26-0/#every-site-can-be-a-web-app-on-ios-and-ipados).
