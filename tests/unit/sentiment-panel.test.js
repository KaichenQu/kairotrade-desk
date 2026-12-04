const { test, describe, beforeEach, afterEach, mock } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');
const React = require('../../web/node_modules/react');
const { renderToStaticMarkup } = require('../../web/node_modules/react-dom/server');

const lib = file => path.resolve(__dirname, '../../web/src/lib', file);
let respond = async () => ({ items: [] });
let lang = 'zh';
const panel = loadTs(path.resolve(__dirname, '../../web/src/features/desk/components/SentimentPanel.tsx'), {
  '../../../lib/api': { fetchSentiment: (...args) => respond(...args) },
  '../../../lib/accountAccess': { useAccountAccess: () => ({ authenticated: true, preview: false }) },
  '../../../lib/futuresContracts': loadTs(lib('futuresContracts.ts')),
  '../../../lib/helpers': loadTs(lib('helpers.ts'), { './indicators': {}, '../i18n': { ui: (_zh, en) => en } }),
  '../../../lib/vendorNeutral': loadTs(lib('vendorNeutral.ts')),
  '../../../i18n': { getLang: () => lang, ui: (zh, en) => (lang === 'en' ? en : zh) },
});
const render = (digest, symbol) => renderToStaticMarkup(React.createElement(panel.SentimentView, { digest, symbol }));
const posts = [1, 2, 3, 4, 5, 6].map(n => ({ url: `https://example.com/p/${n}`, author: `trader${n}`, text: `post ${n}` }));
const digest = { generatedAt: '2026-10-28T15:05:00Z', items: [{ symbol: 'CL', bias: 'bearish', summary: '库存累积压制油价', themes: ['库存'], posts }] };
const withPosts = list => ({ ...digest, items: [{ ...digest.items[0], posts: list }] });
const authors = html => [...html.matchAll(/class="sentiment-author">([^<]+)<\/span>/g)].map(match => match[1]);

test('an unavailable snapshot leaves the aside empty', async () => {
  respond = async () => { throw Object.assign(new Error('Unavailable'), { status: 503 }); };
  const loaded = await panel.loadSentiment();
  assert.equal(loaded, null);
  assert.equal(render(loaded, 'CL1!'), '');
});

test('every reader sees the bias chip, summary, five post authors and a button for the rest', async () => {
  respond = async () => digest;
  const html = render(await panel.loadSentiment(), 'CL1!');
  assert.match(html, /<h2 id="sentiment-title">舆情<\/h2>/);
  assert.match(html, /10-28 08:05 PT/);
  assert.match(html, /data-bias="bearish">空</);
  assert.match(html, /库存累积压制油价/);
  assert.doesNotMatch(html, /<a\b|https?:/);
  assert.deepEqual(authors(html), ['trader1', 'trader2', 'trader3', 'trader4', 'trader5']);
  assert.match(html, /<button type="button" class="sentiment-more" aria-expanded="false"[^>]*>更多 1 条<\/button>/);
  assert.doesNotMatch(html, /sentiment-engagement|原文/);
  assert.equal(render(withPosts(posts.slice(0, 5)), 'CL1!').includes('sentiment-more'), false);
  assert.notEqual(render({ items: [{ ...digest.items[0], symbol: 'cl1!' }] }, 'CL'), '');
});

test('off-topic posts are not rendered and do not count towards the rest button', () => {
  const html = render(withPosts(posts.map((post, index) => (index < 2 ? { ...post, offTopic: true } : post))), 'CL1!');
  assert.deepEqual(authors(html), ['trader3', 'trader4', 'trader5', 'trader6']);
  assert.equal(html.includes('sentiment-more'), false);
  assert.equal(authors(render(withPosts(posts.map(post => ({ ...post, offTopic: false }))), 'CL1!')).length, 5);
  const none = render(withPosts(posts.map(post => ({ ...post, offTopic: true }))), 'CL1!');
  assert.equal(none.includes('sentiment-posts'), false);
  assert.match(none, /库存/);
});

test('posts sort by views, else likes plus reposts, and posts without counts keep their order last', () => {
  const html = render(withPosts([
    { ...posts[0] },
    { ...posts[1], likes: 900, reposts: 200 },
    { ...posts[2], views: 3400000, likes: 10 },
    { ...posts[3] },
    { ...posts[4], views: 12000 },
  ]), 'CL1!');
  assert.deepEqual(authors(html), ['trader3', 'trader5', 'trader2', 'trader1', 'trader4']);
});

test('engagement shows only the counts present, compact in each language', () => {
  const list = [{ ...posts[0], likes: 0, views: 3400000 }, { ...posts[1], reposts: 12345 }];
  const zh = render(withPosts(list), 'CL1!');
  assert.match(zh, /data-metric="likes">.*?<\/svg>0<span class="ui-visually-hidden"> 点赞<\/span>/);
  assert.match(zh, /data-metric="views">.*?<\/svg>340万</);
  assert.match(zh, /data-metric="reposts">.*?<\/svg>1\.2万</);
  assert.equal(zh.match(/data-metric=/g).length, 3);
  lang = 'en';
  try {
    const en = render(withPosts(list), 'CL1!');
    assert.match(en, /data-metric="views">.*?<\/svg>3\.4M<span class="ui-visually-hidden"> views/);
    assert.match(en, /data-metric="reposts">.*?<\/svg>12\.3k</);
  } finally { lang = 'zh'; }
});

test('Chinese mode shows the translation with an 原文 toggle; English mode shows the original', () => {
  const list = [{ ...posts[0], text: 'Crude draws again', zh: '原油库存再度下降' }, { ...posts[1] }];
  const zh = render(withPosts(list), 'CL1!');
  assert.match(zh, /class="sentiment-body">原油库存再度下降<\/p>/);
  assert.doesNotMatch(zh, /Crude draws again/);
  assert.match(zh, /<button type="button" aria-expanded="false" aria-controls="[^"]+-original">原文<\/button>/);
  assert.equal(zh.match(/原文</g).length, 1);
  assert.match(zh, /class="sentiment-body">post 2<\/p>/);
  lang = 'en';
  try {
    const en = render(withPosts(list), 'CL1!');
    assert.match(en, /class="sentiment-body">Crude draws again<\/p>/);
    assert.doesNotMatch(en, /原油库存再度下降|Original/);
  } finally { lang = 'zh'; }
});

test('only a long body clamps, and it gets an expand toggle', () => {
  const html = render(withPosts([{ ...posts[0], zh: '长'.repeat(81) }, { ...posts[1], zh: '短'.repeat(80) }]), 'CL1!');
  assert.equal(html.match(/data-clamped/g).length, 1);
  assert.match(html, /data-clamped="">长+<\/p><div class="sentiment-actions"><button type="button" aria-expanded="false" aria-controls="[^"]+-body">展开<\/button>/);
});

test('post age reads relative to now and drops an unparseable time', () => {
  const now = Date.parse('2026-10-28T15:00:00Z');
  assert.equal(panel.postAge('2026-10-28T14:59:40Z', now), '刚刚');
  assert.equal(panel.postAge('2026-10-28T14:48:00Z', now), '12 分钟前');
  assert.equal(panel.postAge('2026-10-28T12:00:00Z', now), '3 小时前');
  assert.equal(panel.postAge('2026-10-26T12:00:00Z', now), '2 天前');
  assert.equal(panel.postAge(undefined, now), '');
  assert.equal(panel.postAge('2026-10-28T08:00:00,123Z', now), '');
});

test('a chart symbol with no matching item renders nothing', () => {
  assert.equal(render(digest, 'ES1!'), '');
  assert.equal(render(digest, 'MCL1!'), '');
});

test('a =F item meets the bare and continuous chart symbols, and the reverse', () => {
  const item = symbol => ({ items: [{ ...digest.items[0], symbol }] });
  for (const chart of ['ES', 'ES1!', 'es=f']) assert.notEqual(render(item('ES=F'), chart), '', chart);
  for (const stored of ['ES', 'ES1!']) assert.notEqual(render(item(stored), 'ES=F'), '', stored);
  assert.equal(render(item('MCL=F'), 'CL1!'), '');
  assert.equal(render(item('CL=F'), 'MCL1!'), '');
});

test('an invalid digest time drops only the timestamp', () => {
  const html = render({ ...digest, generatedAt: '2026-10-28T08:00:00,123Z' }, 'CL1!');
  assert.match(html, /舆情/);
  assert.match(html, /库存累积压制油价/);
  assert.doesNotMatch(html, / PT</);
});

test('points render as tone-marked bullets in place of the summary; a digest stored before points keeps its summary', () => {
  const points = [{ tone: 'bullish', text: '库存连降三周' }, { tone: 'bearish', text: '跌破 80 美元转空' }, { tone: 'neutral', text: '周四 OPEC 开会' }];
  const html = render({ items: [{ ...digest.items[0], summary: undefined, points }] }, 'CL1!');
  assert.match(html, /<ul class="sentiment-points"><li data-tone="bullish"><span class="ui-visually-hidden">利多 <\/span>库存连降三周<\/li><li data-tone="bearish"><span class="ui-visually-hidden">利空 <\/span>跌破 80 美元转空<\/li><li data-tone="neutral">周四 OPEC 开会<\/li><\/ul>/);
  assert.doesNotMatch(html, /sentiment-summary/);
  assert.match(render({ items: [{ ...digest.items[0], summary: '旧摘要', points: [] }] }, 'CL1!'), /<p class="sentiment-summary">旧摘要<\/p>/);
  assert.doesNotMatch(render(digest, 'CL1!'), /sentiment-points/);
});

test('a post with a gist shows the gist and keeps its full text behind 展开', () => {
  const list = [{ ...posts[0], text: 'Crude draws again', zh: '原油库存再度下降', gist: '库存下降看多', tone: 'bullish' }, { ...posts[1] }];
  const html = render(withPosts(list), 'CL1!');
  assert.match(html, /<p class="sentiment-gist" data-tone="bullish"><span class="ui-visually-hidden">利多 <\/span>库存下降看多<\/p><p id="[^"]+-body" class="sentiment-body" hidden="">原油库存再度下降<\/p>/);
  assert.match(html, /aria-controls="[^"]+-body">展开<\/button><button type="button" aria-expanded="false" aria-controls="[^"]+-original">原文<\/button>/);
  assert.match(html, /class="sentiment-body">post 2<\/p>/);
  assert.equal(html.match(/sentiment-gist/g).length, 1);
});


test('a gist shows in English and every outside text loses links and credit lines', () => {
  lang = 'en';
  try {
    const list = [{ ...posts[0], text: 'Crude draws again https://example.com/x', zh: '原油库存再度下降', gist: 'Draws bullish via Reuters', tone: 'bullish' }];
    const html = render({ ...digest, items: [{ ...digest.items[0], summary: 'Stocks fall (Source: Reuters)', posts: list }] }, 'CL1!');
    assert.match(html, /<p class="sentiment-gist"[^>]*>.*Draws bullish<\/p>/);
    assert.match(html, /Crude draws again <\/p>/);
    assert.match(html, /Stocks fall<\/p>/);
    assert.doesNotMatch(html, /https?:|Reuters/);
  } finally { lang = 'zh'; }
});


test('listed exchange aliases match the base ticker while other exchanges stay distinct', () => {
  const stock = { items: [{ symbol: 'NVDA', bias: 'neutral', themes: [], posts: [] }] };
  assert.equal(panel.sentimentFor(stock, 'NASDAQ:NVDA'), stock.items[0]);
  assert.equal(panel.sentimentFor(stock, 'NYSE:NVDA'), stock.items[0]);
  assert.equal(panel.sentimentFor(stock, 'SSE:NVDA'), null);
});

test('shared post text remains escaped and has no outbound link', () => {
  const html = render(withPosts([{ ...posts[0], author: '<img src=x>', text: '<script>alert(1)</script>' }]), 'CL1!');
  assert.match(html, /&lt;img src=x&gt;/);
  assert.match(html, /&lt;script&gt;alert\(1\)&lt;\/script&gt;/);
  assert.doesNotMatch(html, /<script>|<img /);
  assert.doesNotMatch(html, /<a\b|href=/);
});

describe('an open panel whose symbol has no digest yet', () => {
  const flush = () => new Promise(resolve => setImmediate(resolve));
  const minute = panel.SENTIMENT_RETRY_MS;
  const page = () => Object.assign(new EventTarget(), { hidden: false });
  const reader = answer => {
    const calls = [];
    return { calls, read: signal => { calls.push(signal); return Promise.resolve(answer(calls.length)); } };
  };
  beforeEach(() => mock.timers.enable({ apis: ['setTimeout'] }));
  afterEach(() => mock.timers.reset());

  test('re-reads every minute and stops once the digest arrives', async () => {
    const { calls, read } = reader(n => n === 3);
    panel.retrySentiment(read, page());
    assert.equal(calls.length, 0);
    for (let n = 1; n <= 5; n++) { mock.timers.tick(minute); await flush(); }
    assert.equal(calls.length, 3);
  });

  test('gives up after ten re-reads', async () => {
    const { calls, read } = reader(() => false);
    panel.retrySentiment(read, page());
    for (let n = 1; n <= 15; n++) { mock.timers.tick(minute); await flush(); }
    assert.equal(panel.SENTIMENT_RETRIES, 10);
    assert.equal(calls.length, 10);
  });

  test('a hidden tab does not read; returning to it reads at once', async () => {
    const { calls, read } = reader(() => false);
    const tab = page();
    tab.hidden = true;
    panel.retrySentiment(read, tab);
    for (let n = 1; n <= 3; n++) { mock.timers.tick(minute); await flush(); }
    assert.equal(calls.length, 0);
    tab.hidden = false;
    tab.dispatchEvent(new Event('visibilitychange'));
    assert.equal(calls.length, 1);
    await flush();
    mock.timers.tick(minute); await flush();
    assert.equal(calls.length, 2);
  });

  test('closing the panel or changing the symbol stops the timer and aborts the read in flight', async () => {
    let finish;
    const calls = [];
    const tab = page();
    const stop = panel.retrySentiment(signal => { calls.push(signal); return new Promise(resolve => { finish = resolve; }); }, tab);
    mock.timers.tick(minute);
    assert.equal(calls.length, 1);
    stop();
    assert.equal(calls[0].aborted, true);
    finish(false); await flush();
    mock.timers.tick(minute * 5);
    tab.dispatchEvent(new Event('visibilitychange'));
    assert.equal(calls.length, 1);
  });
});

// Hooks kept by call order, as React keeps them; effects run after each render when their deps change.
function hooks() {
  const slots = [];
  let index = 0;
  let queue = [];
  const react = {
    useState: initial => {
      const slot = slots[index] ??= { value: initial };
      index++;
      return [slot.value, next => { slot.value = typeof next === 'function' ? next(slot.value) : next; }];
    },
    useRef: initial => slots[index++] ??= { current: initial },
    useId: () => 'id',
    useEffect: (run, deps) => {
      const at = index++;
      const slot = slots[at];
      if (slot && deps.every((dep, n) => Object.is(dep, slot.deps[n]))) return;
      queue.push(() => { slot?.cleanup?.(); slots[at] = { deps, cleanup: run() }; });
    },
  };
  const render = (component, props) => { index = 0; queue = []; const out = component(props); queue.forEach(run => run()); return out; };
  const unmount = () => slots.forEach(slot => slot?.cleanup?.());
  return { react, render, unmount };
}

describe('a dock folded behind its toggle', () => {
  const flush = () => new Promise(resolve => setImmediate(resolve));
  const minute = panel.SENTIMENT_RETRY_MS;
  let reads;
  let unmount = () => {};
  beforeEach(() => {
    mock.timers.enable({ apis: ['setTimeout'] });
    global.window = globalThis;
    global.document = Object.assign(new EventTarget(), { hidden: false });
    reads = [];
  });
  afterEach(() => {
    unmount();
    mock.timers.reset();
    delete global.window;
    delete global.document;
  });

  test('re-reads a missing digest only while the body is shown: closing stops the timer and the read in flight', async () => {
    const h = hooks();
    unmount = h.unmount;
    const jsx = { jsx: () => null, jsxs: () => null };
    const { default: SentimentPanel } = loadTs(path.resolve(__dirname, '../../web/src/features/desk/components/SentimentPanel.tsx'), {
      react: h.react,
      'react/jsx-runtime': jsx,
      '../../../lib/api': { fetchSentiment: signal => { reads.push(signal); return reads.length === 1 ? Promise.resolve({ items: [] }) : new Promise(() => {}); } },
      '../../../lib/accountAccess': { useAccountAccess: () => ({ authenticated: true, preview: false }) },
      '../../../lib/futuresContracts': loadTs(lib('futuresContracts.ts')),
      '../../../lib/helpers': loadTs(lib('helpers.ts'), { './indicators': {}, '../i18n': { ui: (_zh, en) => en } }),
      '../../../lib/vendorNeutral': loadTs(lib('vendorNeutral.ts')),
      '../../../i18n': { getLang: () => 'zh', ui: zh => zh },
    });
    const show = async shown => { h.render(SentimentPanel, { symbol: 'CL1!', shown }); await flush(); h.render(SentimentPanel, { symbol: 'CL1!', shown }); };
    await show(false);
    assert.equal(reads.length, 1);
    mock.timers.tick(minute * 10); await flush();
    assert.equal(reads.length, 1);
    await show(true);
    mock.timers.tick(minute); await flush();
    assert.equal(reads.length, 2);
    await show(false);
    assert.equal(reads[1].aborted, true);
    mock.timers.tick(minute * 10); await flush();
    assert.equal(reads.length, 2);
  });

  test('the dock shows sentiment when its toggle is open or when it is not folded', () => {
    for (const [folded, open, shown] of [[true, false, false], [true, true, true], [false, false, true]]) {
      const h = hooks();
      let props;
      const SentimentPanel = () => null;
      const jsx = (type, value) => { if (type === SentimentPanel) props = value; return null; };
      const { default: ContextDock } = loadTs(path.resolve(__dirname, '../../web/src/features/desk/components/ContextDock.tsx'), {
        react: { ...h.react, useState: () => [open, () => {}] },
        'react/jsx-runtime': { jsx, jsxs: jsx },
        'lucide-react': { ChevronDown: () => null },
        '../../../components/MarketStructurePanel': () => null,
        './SentimentPanel': { default: SentimentPanel },
        '../../../lib/useMediaQuery': { useMediaQuery: query => (assert.equal(query, '(max-width: 760px)'), folded) },
        '../../../i18n': { ui: zh => zh },
      });
      h.render(ContextDock, { bars: [], symbol: 'CL1!', interval: '1D', volumeComplete: true });
      assert.equal(props.shown, shown, `folded=${folded} open=${open}`);
    }
  });
});
