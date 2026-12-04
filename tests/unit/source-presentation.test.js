const { test } = require('node:test');
const assert = require('node:assert/strict');
const { readdirSync, readFileSync } = require('node:fs');
const { join, relative } = require('node:path');
const ts = require('../../web/node_modules/typescript');

const root = join(__dirname, '../../web/src');
const providerName = /\b(?:Alpaca|Finnhub|Yahoo|TradingView|Quiver(?:Quant)?|SnapTrade|Plaid|SEC|EDGAR|CFTC|FINRA|BLS|FRED|Reuters|CNBC|Forex ?Factory|Kalshi|Polymarket|StockTwits|AI-Trader|ai4trade|Reddit)\b|雅虎财经|路透社?|美国证券交易委员会|美国劳工统计局|商品期货交易委员会/i;

const namesByPath = {
  // The user's broker and provider selection, setup, error recovery and disconnect controls.
  'lib/connectionCatalog.ts': /alpaca|snaptrade/i,
  'lib/errorCopy.ts': /^该券商暂未向本应用开放 Plaid|^This broker does not offer Plaid/,
  'components/BrokerConnections.tsx': /^(?:snaptrade|plaid|SnapTrade|Plaid)$/,
  'features/connections/components/ProviderRow.tsx': /^(?:snaptrade|plaid|SnapTrade|Plaid(?: Investments)?)$/,
  // Lightweight Charts requires its readable NOTICE and the project link.
  'features/settings/sections/AboutSection.tsx': /TradingView/i,
};

const internalNames = {
  // Transport IDs, cache compatibility and the embedded widget origin.
  'lib/connections.ts': /^(?:snaptrade|plaid|\/plaid\/(?:cancel|resume|complete)|https:\/\/cdn\.plaid\.com\/link\/v2\/stable\/link-initialize\.js)$/,
  'lib/storage.ts': /^(?:kairo-plaid-link-attempt|kairo-snaptrade-popup)$/,
  'main.tsx': /^(?:snaptrade|kairo[-:]snaptrade[-:].*|kairo:snaptrade-return)$/,
  'lib/agentWatch.ts': /^(?:kalshi-fed|kalshi-cpi|polymarket-fed|quiver-ai)$/,
  'features/agentwatch/SourceCards.tsx': /^(?:quiver-ai|ai4trade)$/,
  'components/ScreenerPane.tsx': /^https:\/\/www\.tradingview-widget\.com$/,
  'features/desk/hooks/useLiveStream.ts': /^TradingView$/,
  'features/desk/hooks/useChartFeed.ts': /^TradingView$/,
  'features/connections/snaptradePopup.ts': /^(?:snaptrade|kairo[-:]snaptrade[-:].*)$/,
  'features/connections/hooks/useBrokerActions.ts': /^(?:snaptrade|plaid|https:\/\/dashboard\.snaptrade\.com)$/,
  'features/connections/hooks/usePlaidLink.ts': /plaid/i,
  'features/connections/hooks/useConnectionStatuses.ts': /^(?:snaptrade|plaid)$/,
  'features/connections/brokerStatus.ts': /^(?:snaptrade|plaid)$/,
  'features/connections/components/BrokerDetailsDialog.tsx': /^snaptrade$/,
};

const externalLinks = {
  // Checkout requires the payment service's hosted page.
  'components/TopUpModal.tsx': /^(?:afdianUrl|checkout\.href)$/,
  // The portal manages the user's existing broker authorizations.
  'features/connections/components/ProviderRow.tsx': /^currentStatus\.manageUrl$/,
  // A user-initiated popup or redirect hands off to the broker authorization service.
  'features/connections/hooks/useBrokerActions.ts': /^(?:["']about:blank["']|target\.href)$/,
  'features/connections/snaptradePopup.ts': /^href$/,
  // A browser session is required to authorize a local subscription.
  'components/LocalSubscriptionSettings.tsx': /^(?:['"]about:blank['"]|url)$/,
  // Native OAuth hands off to the configured sign-in provider.
  'lib/auth.ts': /^\{ url: url\.href \}$/,
  // The chart library requires this link alongside its NOTICE.
  'features/settings/sections/AboutSection.tsx': /^https:\/\/www\.tradingview\.com\/$/,
};

function* modules(dir) {
  for (const item of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, item.name);
    if (item.isDirectory()) yield* modules(path);
    else if (/\.[jt]sx?$/.test(item.name)) yield path;
  }
}

test('provider copy and actionable outbound navigation stay within the product allowlists', () => {
  const failures = [];
  for (const path of modules(root)) {
    const name = relative(root, path);
    const file = ts.createSourceFile(path, readFileSync(path, 'utf8'), ts.ScriptTarget.Latest, true);
    const report = (node, detail) => {
      const { line } = file.getLineAndCharacterOfPosition(node.getStart(file));
      failures.push(`${name}:${line + 1} ${detail}`);
    };
    const checkLink = (node, raw) => {
      if (/^(?:\/(?![\/\\])|#)/.test(raw) || externalLinks[name]?.test(raw)) return;
      if (name === 'components/ResearchAnswer.tsx' && raw === 'href') return; // Validated by researchLink.
      if (['components/AuthCallback.tsx', 'components/LoginPage.tsx'].includes(name) && raw === 'path') return; // Internal return route.
      report(node, `unexpected navigation target ${raw}`);
    };
    function visit(node) {
      if ((ts.isStringLiteralLike(node) || ts.isTemplateLiteralToken(node) || ts.isJsxText(node)) && providerName.test(node.text)) {
        const value = node.text.trim();
        if (!namesByPath[name]?.test(value) && !internalNames[name]?.test(value)) report(node, `unexpected provider text ${value}`);
      }
      if (ts.isJsxAttribute(node) && node.name.getText(file) === 'href' && node.initializer) {
        const target = ts.isJsxExpression(node.initializer) ? node.initializer.expression : node.initializer;
        if (target) checkLink(node, ts.isStringLiteral(target) ? target.text : ts.isTemplateExpression(target) ? target.head.text : target.getText(file));
      }
      if (ts.isCallExpression(node) && /^(?:window\.open|Browser\.open|\w+\.location\.(?:assign|replace))$/.test(node.expression.getText(file))) {
        checkLink(node, node.arguments[0]?.getText(file) || '');
      }
      if (ts.isBinaryExpression(node) && node.operatorToken.kind === ts.SyntaxKind.EqualsToken && /\.location\.href$/.test(node.left.getText(file))) {
        checkLink(node, node.right.getText(file));
      }
      ts.forEachChild(node, visit);
    }
    visit(file);
  }
  assert.deepEqual(failures, []);
});
