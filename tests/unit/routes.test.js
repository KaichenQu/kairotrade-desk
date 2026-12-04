const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');
const React = require('../../web/node_modules/react');
const { renderToStaticMarkup } = require('../../web/node_modules/react-dom/server');

let location = { search: '', hash: '' };
const routes = loadTs(path.resolve(__dirname, '../../web/src/routes.tsx'), {
  './i18n': { ui: (zh, en, lang) => lang === 'zh' ? zh : en },
  react: { lazy: load => (String(load).includes('ResearchWorkspace') ? ({ view }) => `research:${view}` : () => 'markets-page') },
  'react-router-dom': { Navigate: ({ to }) => `navigate:${to.pathname}${to.search}${to.hash}`, useLocation: () => location },
  'lucide-react': new Proxy({}, { get: (_, name) => name }),
});
const renderAt = (route, search, hash = '') => {
  location = { search, hash };
  return renderToStaticMarkup(React.createElement(React.Fragment, null, route.element({})));
};

test('the sidebar leads with Markets, Desk, Watch and Strategies; research, plan and journal are the quieter group; all stay in the palette', () => {
  assert.deepEqual(routes.navRoutes('main').map(route => route.title("zh")), ['市场', '交易台', '研究观察', '策略']);
  assert.deepEqual(routes.navRoutes('more').map(route => route.path), ['/research', '/plan', '/journal']);
  assert.deepEqual(routes.navRoutes('bottom').map(route => route.path), ['/connections']);
  assert.equal(routes.routeFor('/research').nav.label("zh"), '研究');
  for (const path of ['/research', '/desk', '/plan', '/journal']) assert.equal(routes.routeFor(path).palette, true);
  assert.equal(routes.routeFor('/markets'), undefined);
});

test('the strategy library, the Scan and a strategy page are routes outside the sidebar and the palette; routeFor matches the :slug', () => {
  assert.equal(routes.routeFor('/strategies/scan').path, '/strategies/scan');
  assert.equal(routes.routeFor('/strategies/c41-core-v2').path, '/strategies/:slug');
  assert.equal(routes.routeFor('/strategies/c41-core-v2').title("zh"), '策略');
  assert.equal(routes.routeFor('/strategies/a/b'), undefined);
  assert.equal(routes.routeFor('/strategies/'), undefined);
  for (const path of ['/strategies/scan', '/strategies/:slug']) {
    const route = routes.ROUTES.find(item => item.path === path);
    assert.equal(route.nav, undefined);
    assert.equal(route.palette, undefined);
  }
});

test('/strategies keeps the library, and forwards a #245 Scan link (?date=) to /strategies/scan with its query', () => {
  const home = routes.routeFor('/strategies');
  const context = { authenticated: true, onSignIn() {} };
  const at = (search, hash = '') => { location = { search, hash }; return renderToStaticMarkup(React.createElement(React.Fragment, null, home.element(context))); };
  assert.equal(at('?date=2026-11-10'), 'navigate:/strategies/scan?date=2026-11-10');
  assert.equal(at('?date=2026-11-10&x=1', '#a'), 'navigate:/strategies/scan?date=2026-11-10&amp;x=1#a');
  assert.equal(at(''), 'markets-page');
  assert.equal(at('?filter=open'), 'markets-page');
});

test('only research params on / count as a legacy research link', () => {
  for (const search of ['?r=abc', '?question=x', '?symbol=NVDA', '?tab=screener&r=abc']) assert.equal(routes.isLegacyResearchSearch(search), true, search);
  for (const search of ['', '?agent=risk', '?tab=screener', '?credits=success']) assert.equal(routes.isLegacyResearchSearch(search), false, search);
});

test('/ forwards a legacy research link to /research with its query and hash, otherwise renders 市场发现', () => {
  const home = routes.routeFor('/');
  assert.equal(renderAt(home, '?r=abc&tab=x', '#a'), 'navigate:/research?r=abc&amp;tab=x#a');
  assert.equal(renderAt(home, '?tab=screener'), 'markets-page');
  assert.equal(renderAt(home, '?question=x&agent=retired&symbol=NVDA', '#a'), 'navigate:/research?question=x&amp;symbol=NVDA#a');
  assert.equal(renderAt(home, '?agent=retired'), 'markets-page');
  assert.equal(renderAt(routes.routeFor('/research'), ''), 'research:research');
});

const scroll = loadTs(path.resolve(__dirname, '../../web/src/lib/scrollMemory.ts'));

test('Back returns to the saved offset, a new page starts at the top, a replace or hash link stays put', () => {
  assert.equal(scroll.scrollTarget('POP', 840, true, ''), 840);
  assert.equal(scroll.scrollTarget('POP', undefined, true, ''), null);
  assert.equal(scroll.scrollTarget('PUSH', 840, true, ''), 0);
  assert.equal(scroll.scrollTarget('PUSH', undefined, false, ''), null);
  assert.equal(scroll.scrollTarget('PUSH', undefined, true, '#notes'), null);
  assert.equal(scroll.scrollTarget('REPLACE', 840, true, ''), null);
});

test('Back to an entry the desk replaced (a symbol picked in the palette) returns to its offset', () => {
  const desk = { key: 'a', path: '/desk', hash: '' };
  const memory = scroll.scrollMemory(desk);
  memory.save(680);
  assert.equal(memory.enter('REPLACE', { ...desk, key: 'b' }, 680), null);
  assert.equal(memory.enter('PUSH', { key: 'c', path: '/research', hash: '' }, 680), 0);
  memory.save(0);
  assert.equal(memory.enter('POP', { ...desk, key: 'b' }, 0), 680);
});

// A content frame that clamps scrollTop to its height, as the browser does; each frame is 16 ms.
class Frame extends EventTarget {
  constructor(height) { super(); this.clientHeight = 400; this.scrollHeight = height; this.top = 0; }
  get scrollTop() { return this.top; }
  set scrollTop(value) { this.top = Math.max(0, Math.min(value, this.scrollHeight - this.clientHeight)); }
}
function hold(scroller, top, onStop) {
  let clock = 0;
  const frames = [];
  const cancel = scroll.holdScroll(scroller, top, step => frames.push(step), () => frames.splice(0), () => clock, onStop);
  const run = count => { for (let n = 0; n < count && frames.length; n++) { clock += 16; frames.shift()(); } };
  return { frames, run, cancel, at: () => clock };
}

test('a restored offset waits for a page whose data arrives after 3 s, and ends once the page is tall enough', () => {
  const page = new Frame(600);
  const h = hold(page, 840);
  h.run(200);
  assert.equal(page.scrollTop, 200);
  page.scrollHeight = 2000;
  h.run(1);
  assert.equal(page.scrollTop, 840);
  assert.equal(h.frames.length, 0);
});

test('a restore gives up after HOLD_MS for a page that never grows', () => {
  const h = hold(new Frame(600), 840);
  h.run(10_000);
  assert.equal(h.frames.length, 0);
  assert.ok(h.at() >= scroll.HOLD_MS && h.at() < scroll.HOLD_MS + 32, String(h.at()));
});

for (const [name, move] of [
  ['the wheel', page => page.dispatchEvent(new Event('wheel'))],
  ['a scrollbar drag', page => { page.scrollTop = 50; }],
]) {
  test(`${name} cancels a restore, so later growth leaves the user's position alone`, () => {
    const page = new Frame(600);
    const h = hold(page, 840);
    h.run(10);
    move(page);
    h.run(1);
    page.scrollHeight = 2000;
    h.run(5);
    assert.notEqual(page.scrollTop, 840);
    assert.equal(h.frames.length, 0);
  });
}

test('the next navigation cancels a restore', () => {
  const page = new Frame(600);
  const h = hold(page, 840);
  h.run(10);
  h.cancel();
  page.scrollHeight = 2000;
  h.run(5);
  assert.equal(page.scrollTop, 200);
});

test('leaving during a restore keeps the target, not the clamped offset; after the wheel, saves are real again', () => {
  const watch = { key: 'a', path: '/watch', hash: '' };
  const research = { key: 'b', path: '/research', hash: '' };
  const memory = scroll.scrollMemory(watch);
  const page = new Frame(600);
  const h = hold(page, 840, memory.hold(840));
  h.run(10);
  memory.save(page.scrollTop);
  assert.equal(page.scrollTop, 200);
  h.cancel();
  assert.equal(memory.enter('PUSH', research, page.scrollTop), 0);
  assert.equal(memory.enter('POP', watch, 0), 840);

  const other = new Frame(600);
  const w = hold(other, 840, memory.hold(840));
  w.run(10);
  other.dispatchEvent(new Event('wheel'));
  memory.save(other.scrollTop);
  assert.equal(memory.enter('PUSH', research, other.scrollTop), 0);
  assert.equal(memory.enter('POP', watch, 0), 200);
});
