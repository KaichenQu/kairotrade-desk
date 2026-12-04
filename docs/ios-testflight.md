# iOS distribution

## Project

| Setting | Value |
|---|---|
| App | KairoTrade |
| Bundle identifier | `com.example.kairotrade` |
| Minimum iOS | 15.0 |
| Native runtime | Capacitor 8, Swift Package Manager |
| Content | Bundled React build, `capacitor://localhost` |
| API | `https://api.example.com` |
| Login callback | `priceaction://auth-callback` |
| Recovery callback | `priceaction://auth-callback?recovery=1` |

From the repository root:

```bash
npm --prefix web ci
KAIRO_IOS_BUNDLE_ID=com.example.kairotrade VITE_API_BASE_URL=https://api.example.com npm --prefix web run ios:prepare
npm --prefix web run ios:open
```

`ios:prepare` typechecks, builds production assets, and syncs the committed Xcode project.
It uses the explicit HTTPS origin in `VITE_API_BASE_URL` and disables Vite env-file loading. Authentication configuration comes from the API's public `/api/config` response.
Set `KAIRO_IOS_BUNDLE_ID` and `KAIRO_IOS_TEAM_ID` as Xcode build settings for signed builds.
Generated web assets, Capacitor JSON, build output, and signing material are ignored by Git.

## Authentication

Add both exact native callback URLs from the table to the existing Supabase redirect allowlist.
Keep the web callbacks configured. OAuth uses PKCE and opens `SFSafariViewController` through
Capacitor Browser; warm and cold callbacks validate the exact scheme, host, and path before
exchanging a code. URL bearer tokens are rejected. Recovery links must be opened on the same
installation that requested them because the PKCE verifier is local to that installation.
See [Capacitor Browser](https://capacitorjs.com/docs/apis/browser).

The deployment script explicitly permits `capacitor://localhost` alongside the web origin in
`CORS_ORIGINS`. The existing backend still requires bearer authentication for private routes;
the native origin does not grant access. This configuration takes effect with the next backend
deployment. Provider redirects and a real device sign-in still need end-to-end verification.

## Distribution checklist

| Requirement | Current state |
|---|---|
| Full Xcode 26 or newer and Node 22+ | Select the full Xcode installation for native compilation and Simulator tests. See [Capacitor requirements](https://capacitorjs.com/docs/getting-started/environment-setup). |
| Apple Developer Program team, app identifier and signing | Not configured or inspected; an authorized owner must select the team in Xcode. See [membership](https://developer.apple.com/programs/). |
| App Store Connect app record | Not created or inspected; use the matching bundle identifier. See [app records](https://developer.apple.com/help/app-store-connect/create-an-app-record/add-a-new-app). |
| App identity and version | 1024px opaque icon is rendered from `web/public/brand.svg`; display name is KairoTrade. Increment the build number for each upload. |
| Privacy and encryption declarations | Complete accurate privacy disclosures and export-compliance answers. `ITSAppUsesNonExemptEncryption=false` describes the current standard HTTPS usage and must be reassessed if encryption changes. See [privacy details](https://developer.apple.com/app-store/app-privacy-details/) and [export compliance](https://developer.apple.com/help/app-store-connect/manage-app-information/overview-of-export-compliance). |
| Authentication review | If Google login is offered, review Apple's equivalent-login requirements and configure Sign in with Apple as applicable. Apple provider configuration is not verified. See [guideline 4.8](https://developer.apple.com/app-store/review/guidelines/#login-services). |
| Account deletion | Email account creation exists; no account-deletion flow was found. Add in-app deletion before review where required by [guideline 5.1.1](https://developer.apple.com/app-store/review/guidelines/#data-collection-and-storage). |
| Native commerce and broker connections | Credit checkout and broker authorization remain web-oriented. Native broker mutations are intentionally rejected by existing origin checks; cookie-bound broker callbacks and native payment policy need a separate implementation and device verification. |
| Device validation | Verify login/logout, recovery, cold launch, safe areas, keyboard, charts, network failures, and background/resume on an iPhone. Browser mocks do not exercise WKWebView or Apple signing. |
| Archive and upload | Not performed. After the preceding items, use Xcode Product > Archive, then Organizer > Distribute App > App Store Connect. |

[TestFlight](https://developer.apple.com/help/app-store-connect/test-a-beta-version/testflight-overview/)
uses builds uploaded to App Store Connect. The first external beta build requires review; internal
testers use App Store Connect access. No account setup, signing, upload, or tester invitation is
performed by the preparation command.
