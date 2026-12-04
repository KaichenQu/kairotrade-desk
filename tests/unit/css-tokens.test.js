const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

// Each package lowers only the entries for its owned files. New files start at zero.
const baseline = {
  "web/src/features/agentwatch/agent-watch.css": 0,
  "web/src/index.css": 0,
  "web/src/styles/analysis-chart.css": 0,
  "web/src/styles/analysis.css": 0,
  "web/src/styles/base.css": 0,
  "web/src/styles/broker-connections.css": 0,
  "web/src/styles/chart-studio.css": 0,
  "web/src/styles/desk-legacy.css": 0,
  "web/src/styles/desk.css": 0,
  "web/src/styles/disclosure-research.css": 0,
  "web/src/styles/dock.css": 0,
  "web/src/styles/indicators.css": 0,
  "web/src/styles/journal.css": 0,
  "web/src/styles/login.css": 0,
  "web/src/styles/market-compare.css": 0,
  "web/src/styles/market-heatmap.css": 0,
  "web/src/styles/market-table.css": 0,
  "web/src/styles/markets.css": 0,
  "web/src/styles/materials.css": 0,
  "web/src/styles/native.css": 0,
  "web/src/styles/official-data.css": 0,
  "web/src/styles/options-tool-button.css": 0,
  "web/src/styles/options-workbench.css": 0,
  "web/src/styles/price-action.css": 0,
  "web/src/styles/research.css": 1,
  "web/src/styles/screener.css": 0,
  "web/src/styles/select.css": 0,
  "web/src/styles/settings.css": 0,
  "web/src/styles/shadcn-bridge.css": 0,
  "web/src/styles/shell.css": 0,
  "web/src/styles/shot.css": 0,
  "web/src/styles/sparkline.css": 0,
  "web/src/styles/ticker-tape.css": 0,
  "web/src/styles/trade-plan.css": 0,
  "web/src/styles/ui.css": 0,
  "web/src/styles/watchlist.css": 0,
  "web/src/styles/workspace.css": 0
};

function countRawTokens(css) {
  const declarations = css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/(border-radius|z-index|font-size|(?:transition|animation)(?:-[\w-]+)?)\s*:\s*([^;{}]+)/g);
  let count = 0;
  for (const [, property, value] of declarations) {
    if (property === 'border-radius' || property === 'font-size') count += /(?<![\w-])\d*\.?\d+px\b/.test(value);
    else if (property === 'z-index') count += /^\s*\d+(?:\.\d+)?\s*$/.test(value) && Number(value) > 1;
    else count += /(?<![\w-])\d*\.?\d+(?:ms|s)\b/.test(value);
  }
  return count;
}
function cssFiles(dir) {
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap(entry => {
    const file = path.join(dir, entry.name);
    return entry.isDirectory() ? cssFiles(file) : entry.name.endsWith('.css') && entry.name !== 'tokens.css' ? [file] : [];
  });
}
const root = path.resolve(__dirname, '../..');
test('Motion Kit skin hooks follow the app theme', () => {
  const css = fs.readFileSync(path.join(root, 'web/src/styles/tokens.css'), 'utf8');
  for (const hook of ['surface', 'ink', 'line', 'accent', 'success', 'danger', 'shadow']) {
    const declarations = [...css.matchAll(new RegExp(`--mk-${hook}\\s*:\\s*([^;]+);`, 'g'))];
    assert.ok(declarations.length, `Missing --mk-${hook}`);
    for (const [, value] of declarations) assert.match(value.trim(), /^var\(--(?!mk-)[\w-]+\)$/, `--mk-${hook} must use a host token`);
  }
});
test('CSS raw-token counts never exceed each file baseline', () => {
  for (const file of cssFiles(path.join(root, 'web/src'))) {
    const relative = path.relative(root, file).split(path.sep).join('/');
    const actual = countRawTokens(fs.readFileSync(file, 'utf8'));
    assert.ok(actual <= (baseline[relative] || 0), `${relative}: ${actual} raw declarations exceeds ${baseline[relative] || 0}; use tokens.css`);
  }
});
test('ratchet catches decimal and shorthand raw values but permits tokens and raised layer 1', () => {
  assert.equal(countRawTokens('a { border-radius: 4px 8px; z-index: 2; font-size: 10.5px; transition: opacity .2s; animation-duration: 120ms; }'), 5);
  assert.equal(countRawTokens('/* font-size: 99px; */ a { border-radius: var(--radius-card); z-index: 1; font-size: var(--text-sm); transition: opacity var(--dur-fast); animation: fade var(--dur-fade); }'), 0);
});

// CSS media queries cannot read a variable, so every height query in the stylesheets spells out the one range that
// TypeScript imports from web/src/lib/useMediaQuery.ts, and no TypeScript file spells it out again.
test('the wide, short window range has one definition', () => {
  const source = fs.readFileSync(path.join(root, 'web/src/lib/useMediaQuery.ts'), 'utf8');
  const range = /export const SHORT_WINDOW = "([^"]+)"/.exec(source)?.[1];
  assert.ok(range, 'SHORT_WINDOW is not exported from useMediaQuery.ts');
  const preludes = [...cssFiles(path.join(root, 'web/src')), path.join(root, 'web/src/styles/tokens.css')].flatMap(file =>
    [...fs.readFileSync(file, 'utf8').matchAll(/@media([^{]*height[^{]*)\{/g)].map(([, prelude]) => ({ file: path.relative(root, file), prelude })));
  assert.deepEqual([...new Set(preludes.map(item => item.file))].sort(), ['web/src/styles/chart-studio.css', 'web/src/styles/tokens.css', 'web/src/styles/workspace.css']);
  // A phone-width query may pair the same height threshold with its own width (chart-studio.css, the narrowest desk).
  const height = /\(max-height: [^)]+\)/.exec(range)[0];
  for (const { file, prelude } of preludes) assert.ok(prelude.includes(range) || (prelude.includes(height) && /max-width: 680px/.test(prelude)), `${file}: @media${prelude}`);
  const sources = file => fs.readdirSync(file, { withFileTypes: true }).flatMap(entry => entry.isDirectory()
    ? sources(path.join(file, entry.name)) : /\.tsx?$/.test(entry.name) ? [path.join(file, entry.name)] : []);
  const spelled = sources(path.join(root, 'web/src')).filter(file => fs.readFileSync(file, 'utf8').includes('max-height: 660px')).map(file => path.relative(root, file));
  assert.deepEqual(spelled, ['web/src/lib/useMediaQuery.ts']);
});

// A 100vh height is the large viewport on a phone, taller than the screen while the browser bar shows: every 100vh in a
// rule has the same property in dvh after it (the vh value first, the fallback a browser without dvh keeps).
test('every 100vh has a dvh companion', () => {
  const missing = [];
  for (const file of cssFiles(path.join(root, 'web/src'))) {
    const css = fs.readFileSync(file, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    for (const [, body] of css.matchAll(/\{([^{}]*)\}/g))
      for (const [, prop] of body.matchAll(/([\w-]+)\s*:[^;]*\b100vh\b/g))
        if (!new RegExp('(^|[;{\\s])' + prop + '\\s*:[^;]*\\b100vh\\b[\\s\\S]*(^|[;{\\s])' + prop + '\\s*:[^;]*\\d+dvh').test(body)) missing.push(path.relative(root, file) + ': ' + prop);
  }
  assert.deepEqual(missing, []);
});

// The desk's phone rules reach a book segment too; CSS spells the range once (chart-studio.css) and TypeScript imports it.
test('the desk phone range has one definition', () => {
  const source = fs.readFileSync(path.join(root, 'web/src/lib/useMediaQuery.ts'), 'utf8');
  const range = /export const PHONE_DESK = "([^"]+)"/.exec(source)?.[1];
  assert.ok(range, 'PHONE_DESK is not exported from useMediaQuery.ts');
  assert.ok(fs.readFileSync(path.join(root, 'web/src/styles/chart-studio.css'), 'utf8').includes('@media ' + range + ' {'), 'chart-studio.css: @media ' + range);
  const sources = file => fs.readdirSync(file, { withFileTypes: true }).flatMap(entry => entry.isDirectory()
    ? sources(path.join(file, entry.name)) : /\.tsx?$/.test(entry.name) ? [path.join(file, entry.name)] : []);
  const spelled = sources(path.join(root, 'web/src')).filter(file => fs.readFileSync(file, 'utf8').includes('horizontal-viewport-segments: 2) and (max-width: 1040px)')).map(file => path.relative(root, file));
  assert.deepEqual(spelled, ['web/src/lib/useMediaQuery.ts']);
});
