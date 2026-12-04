const { defineConfig } = require('@playwright/test');

const smoke = process.env.KAIRO_SMOKE === '1';
// KAIRO_E2E_TIER=full: all specs against Vite and intercepted API fixtures only, no Go server.
const fullVite = !smoke && process.env.KAIRO_E2E_TIER === 'full';
const uiPort = Number(process.env.KAIRO_TEST_PORT || 5174);
if (!Number.isInteger(uiPort) || uiPort < 1 || uiPort > 65535) throw new Error('Invalid KAIRO_TEST_PORT');
const uiOrigin = `http://127.0.0.1:${uiPort}`;
process.env.TEST_BASE_URL ||= uiOrigin;
const smokeSpecs = ['research-workspace.spec.js', 'guest-access.spec.js', 'analysis-chart.spec.js', 'market-compare.spec.js', 'indicators.spec.js'];
// Tests that failed on GitHub runners in the Vite-only tier twice in a row (live-stream reconnect clock, popup handoff to an external SnapTrade URL); the nightly real-server run keeps them.
const nightlyOnly = [/离开图表标签会关闭实时流和待执行的重连/, /SnapTrade 直接预留弹窗并进入服务端生成的官方授权地址/];
module.exports = defineConfig({
  grepInvert: fullVite ? nightlyOnly : undefined,
  testDir: './tests',
  // The CI smoke project uses only Vite and intercepted API fixtures.
  testMatch: smoke ? smokeSpecs : [
    'research-workspace.spec.js', 'ticker-tape.spec.js', 'chart-studio.spec.js', 'chart-cache.spec.js',
    'connections.spec.js', 'disclosures.spec.js', 'price-action.spec.js',
    'news-flash.spec.js', 'market-home.spec.js', 'markets-merge.spec.js', 'market-heatmap.spec.js', 'settings.spec.js',
    'auth.spec.js', 'language.spec.js', 'watchlist.spec.js', 'watchlist-motion.spec.js', 'motion-kit.spec.js', 'depth-quotes.spec.js', 'depth-feedback.spec.js',
    'depth-index-freshness.spec.js', 'depth-figure-fallback.spec.js', 'depth-pointer-surfaces.spec.js', 'scan-motion.spec.js', 'overlay-exit.spec.js',
    'analysis-chart.spec.js', 'options-workbench.spec.js', 'official-data.spec.js', 'data-source-presentation.spec.js',
    'screenshot-analysis.spec.js', 'macro-tone.spec.js', 'news-tone.spec.js', 'nav-shell.spec.js', 'layout-guard.spec.js', 'shared-select.spec.js', 'bundle-loading.spec.js', 'journal-workspace.spec.js', 'api-origin.spec.js', 'indicators.spec.js', 'workspace-navigation.spec.js', 'market-compare.spec.js', 'private-storage.spec.js', 'guest-access.spec.js', 'pwa.spec.js', 'monetization.spec.js', 'agent-watch.spec.js', 'trade-plan.spec.js', 'data-sources.spec.js', 'strategies.spec.js', 'strategy-library.spec.js', 'watch-picks.spec.js', 'drawings.spec.js', 'page-scale.spec.js', 'chart-first-load.spec.js', 'desk-structures.spec.js', 'desk-structures-tint.spec.js',
  ],
  timeout: 30000,
  retries: process.env.CI ? 1 : 0,
  failOnFlakyTests: !!process.env.CI,
  workers: process.env.CI ? 4 : 2,
  webServer: [
    ...(!(smoke || fullVite || process.env.KAIRO_VITE_ONLY === '1') ? [
    { command: 'NODE_ENV=development ALLOW_LOCAL_PREVIEW=true npm start', url: 'http://127.0.0.1:3000/api/config', reuseExistingServer: !process.env.CI, timeout: 120000 },
    ] : []),
    { command: `KAIRO_NATIVE_BUILD=1 npm --prefix web run dev -- --host 127.0.0.1 --port ${uiPort} --strictPort`, url: uiOrigin, reuseExistingServer: !process.env.CI && !process.env.KAIRO_TEST_PORT, timeout: 30000 },
  ],
  use: {
    baseURL: process.env.TEST_BASE_URL || uiOrigin,
    headless: true,
    // Most UI specs exercise the Chinese copy. The language spec overrides storageState.
    storageState: {
      cookies: [],
      origins: [{ origin: new URL(process.env.TEST_BASE_URL).origin, localStorage: [{ name: 'ab-lang', value: 'zh' }] }],
    },
    launchOptions: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE
      ? { executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE }
      : {},
  },
  projects: [
    { name: 'chromium', use: { browserName: 'chromium' } },
  ],
  reporter: 'list',
});
