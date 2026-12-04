'use strict';
const { test } = require('node:test');
const os = require('node:os');
const { pathToFileURL } = require('node:url');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const ts = require('../../web/node_modules/typescript');
const { loadTs } = require('./load-ts');
const root = path.resolve(__dirname, '../..');
const denied = /deepseek|grok|claude|anthropic|openai|chatgpt|gpt-|codex|gemini/i;

// Exact literals only: these identify user-selected personal APIs, secure OAuth destinations,
// or the temporary compatibility input accepted by the public-id migration.
const exceptions = [
  ['web/src/features/settings/modelPresets.ts', 'https://api.deepseek.com', 'User-selected personal API endpoint'],
  ['web/src/features/settings/modelPresets.ts', 'https://api.openai.com/v1', 'User-selected personal API endpoint'],
];

test('web string literals contain no private model identity outside explicit exceptions', () => {
  const used = new Set();
  const allowed = new Map(exceptions.map(([file, value, reason]) => [`${file}\0${value}`, reason]));
  const walk = dir => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const file = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        if (!/^(tests?|fixtures?|__tests__)$/.test(entry.name)) walk(file);
      } else if (/\.[jt]sx?$/.test(entry.name) && !/\.(test|spec)\.[jt]sx?$/.test(entry.name)) {
        const relative = path.relative(root, file).split(path.sep).join('/');
        const source = ts.createSourceFile(file, fs.readFileSync(file, 'utf8'), ts.ScriptTarget.Latest, true);
        const visit = node => {
          if (ts.isStringLiteralLike(node) || ts.isJsxText(node) || ts.isTemplateHead(node) || ts.isTemplateMiddle(node) || ts.isTemplateTail(node)) {
            const value = ts.isJsxText(node) ? node.text.trim() : node.text;
            if (denied.test(value)) {
              const key = `${relative}\0${value}`;
              const line = source.getLineAndCharacterOfPosition(node.getStart(source)).line + 1;
              assert.ok(allowed.has(key), `${relative}:${line}: private literal ${JSON.stringify(value)}`);
              used.add(key);
            }
          }
          ts.forEachChild(node, visit);
        };
        visit(source);
      }
    }
  };
  walk(path.join(root, 'web/src'));
  for (const key of allowed.keys()) assert.ok(used.has(key), `Remove stale literal exception: ${key}`);
});

const visibleVendor = /\b(?:qwen|moonshot|kimi|openrouter|dashscope)\b|百炼|通义千问/i;
const copyAttributes = new Set(['aria-label', 'alt', 'label', 'placeholder', 'title']);
const copyProperties = new Set(['ariaLabel', 'description', 'heading', 'label', 'placeholder', 'title']);

function visibleVendorCopy(file, input) {
  const source = ts.createSourceFile(file, input, ts.ScriptTarget.Latest, true);
  const hits = [];
  function visit(node, visible = false) {
    if (ts.isJsxAttribute(node)) {
      if (node.initializer) visit(node.initializer, copyAttributes.has(node.name.getText(source)));
      return;
    }
    if (ts.isPropertyAssignment(node)) {
      visit(node.initializer, copyProperties.has(node.name.getText(source)));
      return;
    }
    if (ts.isJsxExpression(node) && ts.isJsxElement(node.parent)) visible = true;
    if (ts.isCallExpression(node) && ['ui', 'text'].includes(node.expression.getText(source))) {
      node.arguments.slice(0, 2).forEach(argument => visit(argument, true));
      return;
    }
    if ((visible || ts.isJsxText(node)) && (ts.isStringLiteralLike(node) || ts.isJsxText(node) || ts.isTemplateLiteralToken(node)) && visibleVendor.test(node.text)) {
      const { line } = source.getLineAndCharacterOfPosition(node.getStart(source));
      hits.push(`${file}:${line + 1}: ${JSON.stringify(node.text)}`);
    }
    ts.forEachChild(node, child => visit(child, visible));
  }
  visit(source);
  return hits;
}

test('web labels omit additional model vendors while preset IDs and addresses remain legal', () => {
  const src = path.join(root, 'web/src');
  const hits = fs.readdirSync(src, { recursive: true }).filter(file => /\.[jt]sx?$/.test(file))
    .flatMap(file => visibleVendorCopy(file, fs.readFileSync(path.join(src, file), 'utf8')));
  assert.deepEqual(hits, [], hits.join('\n'));
});

test('additional vendor label guard catches visible copy, not wiring', () => {
  const input = `
    const presets = { 'qwen': 'https://dashscope.aliyuncs.com' };
    const view = <SelectOption value="openrouter">Qwen</SelectOption>;
    const input = <input placeholder="https://openrouter.ai/api/v1" />;
    const tip = ui('模型', 'Moonshot');
    const buttons = [{ label: 'Kimi' }];
    const caption = <span>{'DashScope'}</span>;
  `;
  assert.equal(visibleVendorCopy('fixture.tsx', input).length, 5);
});

for (const [old, current] of [['grok', 'kairo-high'], ['codex', 'local-browser'], ['claude', 'local-client']]) {
  test(`saved ${old} reads as ${current} and the next save writes its public id`, () => {
    let raw = old;
    let saved;
    const window = { location: { protocol: 'http:', hostname: '127.0.0.1' }, dispatchEvent() {} };
    const previous = global.window;
    global.window = window;
    try {
      const model = loadTs(path.join(root, 'web/src/lib/localModel.ts'), {
        react: {}, './apiOrigin': {}, './errorCopy': { LOCAL_MODEL_COPY: {} }, '../i18n': { ui: zh => zh },
        './storage': { KEYS: { researchProvider: { area: 'local' } }, readRaw: () => raw, physicalKey: () => 'provider', storageArea: () => ({ setItem: (_key, value) => { saved = raw = value; } }) },
      });
      assert.equal(model.getResearchProvider(), current);
      assert.equal(saved, undefined);
      assert.ok(model.selectableProviders(current, [{ id: old, available: true }], [{ id: 'grok' }], true).includes(current));
      model.setResearchProvider(model.getResearchProvider());
      assert.equal(saved, current);
      assert.equal(model.getResearchProvider(), current);
      assert.equal(model.isHighProvider({ id: 'grok' }), true);
      assert.equal(model.isHighProvider({ id: 'kairo-high' }), true);
      assert.equal(model.isHighProvider({ id: 'unknown' }), false);
    } finally { global.window = previous; }
  });
}

test('web/src never spells the legacy provider ids, comments included', () => {
  const legacy = /\b(grok|codex|claude)\b/i;
  const walk = dir => fs.readdirSync(dir, { withFileTypes: true }).forEach(entry => {
    const file = path.join(dir, entry.name);
    if (entry.isDirectory()) return walk(file);
    if (!/\.(tsx?|jsx?|css|json|html)$/.test(entry.name)) return;
    assert.ok(!legacy.test(fs.readFileSync(file, 'utf8')), `${path.relative(root, file)} mentions a legacy provider id`);
  });
  walk(path.join(root, 'web/src'));
});

const withWindow = fn => {
  const previous = global.window;
  global.window = { location: { protocol: 'http:', hostname: '127.0.0.1' }, dispatchEvent() {} };
  return Promise.resolve().then(fn).finally(() => { global.window = previous; });
};

test('an unknown stored provider reads as server', () => withWindow(() => {
  const model = loadTs(path.join(root, 'web/src/lib/localModel.ts'), {
    react: {}, './apiOrigin': {}, './errorCopy': { LOCAL_MODEL_COPY: {} }, '../i18n': { ui: zh => zh },
    './storage': { KEYS: { researchProvider: { area: 'local' } }, readRaw: () => 'something-else', physicalKey: () => 'provider', storageArea: () => ({ setItem() {} }) },
  });
  assert.equal(model.getResearchProvider(), 'server');
}));

const connect = authorizationUrl => withWindow(() => loadTs(path.join(root, 'web/src/lib/localModel.ts'), {
  react: {}, './apiOrigin': { ApiError: class extends Error {}, apiJSON: async () => ({ authorizationUrl }) },
  './errorCopy': { LOCAL_MODEL_COPY: {} }, '../i18n': { ui: zh => zh },
  './storage': { KEYS: { researchProvider: { area: 'local' } }, readRaw: () => null, physicalKey: () => 'provider', storageArea: () => ({ setItem() {} }) },
}).connectLocalModel());

test('connectLocalModel accepts the real authorization URL', async () => {
  const url = 'https://auth.openai.com/oauth/authorize?client_id=x';
  assert.equal(await connect(url), url);
});

for (const bad of [
  'https://auth.openai.com.evil.test/', 'https://evil.test/', 'http://auth.openai.com/',
  'https://auth.openai.com:8443/', 'https://user@auth.openai.com/', 'https://auth.openai.com/oauth/authorize#hash',
]) {
  test(`connectLocalModel rejects ${bad}`, async () => {
    await assert.rejects(connect(bad), /订阅授权地址无效/);
  });
}

const checker = import(pathToFileURL(path.join(root, 'scripts/check-bundle-vendors.mjs')).href);
const PRESETS = 'export default{c:`https://api.deepseek.com`,d:"https://api.openai.com/v1"};';
const scan = async files => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'bundle-check-'));
  try {
    for (const [name, text] of Object.entries(files)) {
      fs.mkdirSync(path.dirname(path.join(dir, name)), { recursive: true });
      fs.writeFileSync(path.join(dir, name), text);
    }
    return (await checker).scanDist(dir);
  } finally { fs.rmSync(dir, { recursive: true, force: true }); }
};

test('bundle check: a preset chunk with only the allowlisted literals passes', async () => {
  const result = await scan({ 'assets/model-presets-ab12.js': PRESETS, 'assets/index-x.js': 'console.log(1)' });
  assert.deepEqual([result.hits, result.unused], [[], []]);
});

for (const [name, files, hitFile] of [
  ['a vendor in another chunk', { 'assets/index-x.js': 'x="claude"' }, 'assets/index-x.js'],
  ['an allowlisted string outside the preset chunk', { 'assets/index-x.js': 'x="DeepSeek"' }, 'assets/index-x.js'],
  ['an unlisted vendor inside the preset chunk', { 'assets/model-presets-ab12.js': PRESETS + 'x="Gemini";' }, 'assets/model-presets-ab12.js'],
  ['a vendor in css', { 'assets/index-x.css': '/* anthropic */' }, 'assets/index-x.css'],
  ['an embedded allowlisted string', { 'assets/model-presets-ab12.js': PRESETS + 'x="DeepSeekV3";' }, 'assets/model-presets-ab12.js'],
  ['the bare word opus', { 'assets/index-x.js': 'x="opus"' }, 'assets/index-x.js'],
]) {
  test(`bundle check: ${name} fails`, async () => {
    const result = await scan({ 'assets/model-presets-ab12.js': PRESETS, ...files });
    assert.ok(result.hits.some(hit => hit.file === hitFile), JSON.stringify(result.hits));
  });
}

test('bundle check: a missing preset chunk reports unused allowlist entries', async () => {
  const result = await scan({ 'assets/index-x.js': 'x=1' });
  assert.ok(result.unused.includes('https://api.deepseek.com') && result.unused.includes('https://api.openai.com/v1'));
});

test('bundle check: a content hash that spells a vendor passes, the chunk name beside it does not', async () => {
  const hashed = { 'assets/model-presets-ab12.js': PRESETS, 'assets/index-DuO9xaiX.js': 'x=1', 'assets/main-x.js': 'import("./index-DuO9xaiX.js")' };
  assert.deepEqual((await scan(hashed)).hits, []);
  const named = { 'assets/model-presets-ab12.js': PRESETS, 'assets/gemini-Ab3dEf9h.js': 'x=1', 'assets/main-x.js': 'import("./gemini-Ab3dEf9h.js")' };
  assert.deepEqual((await scan(named)).hits.map(hit => hit.match), ['gemini']);
});

test('bundle check: opusculum passes', async () => {
  const result = await scan({ 'assets/model-presets-ab12.js': PRESETS, 'assets/index-x.js': 'x="opusculum"' });
  assert.deepEqual(result.hits, []);
});
