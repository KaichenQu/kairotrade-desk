const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');

class SnapshotPendingError extends Error {
  constructor(retryAfterSeconds) { super('pending'); this.retryAfterSeconds = retryAfterSeconds; }
}
const flush = () => new Promise(resolve => setImmediate(resolve));
const snapshot = (fetchedAt = '2026-10-28T12:00:00Z', status = 'partial') => ({
  status, partial: status === 'partial', fetchedAt, items: [], filingCount: 2, failedFilings: status === 'partial' ? 1 : 0,
});

function fixture(t, respond) {
  const saved = { document: global.document, setTimeout: global.setTimeout, clearTimeout: global.clearTimeout };
  const document = new EventTarget();
  document.hidden = false;
  global.document = document;
  let now = 0;
  let timerID = 0;
  const timers = new Map();
  global.setTimeout = (callback, wait) => { const id = ++timerID; timers.set(id, { at: now + wait, callback }); return id; };
  global.clearTimeout = id => timers.delete(id);
  // Hooks are kept by call order, as React does; `lines` holds the props of each StateLine the last render made.
  let effect, cleanup, states = [], hook = 0, lines = [];
  const requests = [];
  const StateLine = () => null;
  const jsx = (type, props) => { if (type === StateLine) lines.push(props); return null; };
  const { Form4Table } = loadTs(path.resolve('web/src/features/disclosures/components/Form4Table.tsx'), {
    react: {
      useEffect: start => { effect = start; },
      useState: initial => {
        const index = hook++;
        if (!(index in states)) states[index] = initial;
        return [states[index], next => { states[index] = typeof next === 'function' ? next(states[index]) : next; }];
      },
    },
    '../../../components/ui/Section': { Section: () => null },
    '../../../components/ui/StateLine': { StateLine },
    'react/jsx-runtime': { jsx, jsxs: jsx },
    'lucide-react': { ArrowUpRight: () => null, LoaderCircle: () => null },
    '../../../lib/apiOrigin': {
      SnapshotPendingError,
      apiJSON: async (url, init) => { requests.push({ url, signal: init.signal }); return respond(requests.length, url); },
    },
    '../../../i18n': { ui: zh => zh },
    '../disclosureFormat': { count: String, formatDate: String },
  });
  function render(symbol) { hook = 0; lines = []; Form4Table({ symbol }); }
  function mount(symbol = 'NVDA') {
    cleanup?.();
    states = [];
    render(symbol);
    cleanup = effect();
  }
  // Re-renders with the current hook state and re-runs the effect, as a dependency change would.
  function rerun(symbol = 'NVDA') {
    render(symbol);
    cleanup?.();
    cleanup = effect();
  }
  function unmount() { cleanup?.(); cleanup = undefined; }
  t.after(() => {
    unmount();
    global.setTimeout = saved.setTimeout;
    global.clearTimeout = saved.clearTimeout;
    if (saved.document === undefined) delete global.document;
    else global.document = saved.document;
  });
  return {
    mount, rerun, render, unmount, requests, state: () => states[0], lines: () => lines,
    nextDelay: () => timers.size ? Math.min(...[...timers.values()].map(timer => timer.at)) - now : null,
    async hidden(value) { document.hidden = value; document.dispatchEvent(new Event('visibilitychange')); await flush(); },
    async advance(ms) {
      const until = now + ms;
      for (;;) {
        const due = [...timers].filter(([, timer]) => timer.at <= until).sort((a, b) => a[1].at - b[1].at)[0];
        if (!due) break;
        const [id, timer] = due;
        now = timer.at;
        timers.delete(id);
        timer.callback();
        await flush();
      }
      now = until;
      await flush();
    },
  };
}

test('Form 4 keeps pending across a StrictMode effect replay until the response phase changes', async t => {
  let phase = 'pending';
  const f = fixture(t, () => {
    if (phase === 'pending') throw new SnapshotPendingError(3);
    return snapshot();
  });
  f.mount();
  f.mount();
  await flush();
  assert.equal(f.requests.length, 2);
  assert.equal(f.requests[0].signal.aborted, true);
  assert.equal(f.state().pending, true);
  assert.equal(f.nextDelay(), 3000);
  phase = 'partial';
  await f.advance(3000);
  assert.equal(f.requests.length, 3);
  assert.equal(f.state().value.status, 'partial');
  assert.equal(f.nextDelay(), 300000);
});

test('Form 4 doubles unchanged snapshot reads to ten minutes and resets on a new fetchedAt', async t => {
  let value = snapshot();
  const f = fixture(t, () => value);
  f.mount();
  await flush();
  for (const [wait, next] of [[300000, 600000], [600000, 600000]]) {
    assert.equal(f.nextDelay(), wait);
    const before = f.requests.length;
    await f.advance(wait - 1);
    assert.equal(f.requests.length, before);
    await f.advance(1);
    assert.equal(f.requests.length, before + 1);
    assert.equal(f.nextDelay(), next);
  }
  value = snapshot('2026-10-28T12:01:00Z');
  await f.advance(600000);
  assert.equal(f.nextDelay(), 300000);
  value = snapshot('2026-10-28T12:02:00Z', 'ready');
  await f.advance(300000);
  assert.equal(f.nextDelay(), null);
});

test('Form 4 suspends hidden-tab polls, retains rows and resumes pending work on visibility', async t => {
  const value = { ...snapshot(), items: [{ id: 'retained' }] };
  const f = fixture(t, () => value);
  f.mount();
  await flush();
  await f.hidden(true);
  assert.equal(f.nextDelay(), null);
  await f.advance(600000);
  assert.equal(f.requests.length, 1);
  assert.equal(f.state().value.items[0].id, 'retained');
  await f.hidden(false);
  assert.equal(f.requests.length, 2);
  assert.equal(f.nextDelay(), 600000);
  f.unmount();
  await f.hidden(true);
  await f.hidden(false);
  await f.advance(600000);
  assert.equal(f.requests.length, 2);
});

test('Form 4 skips even the first read while hidden and does not poll a complete snapshot on return', async t => {
  const f = fixture(t, () => snapshot('2026-10-28T12:00:00Z', 'ready'));
  await f.hidden(true);
  f.mount();
  await flush();
  assert.equal(f.requests.length, 0);
  await f.hidden(false);
  assert.equal(f.requests.length, 1);
  await f.hidden(true);
  await f.hidden(false);
  assert.equal(f.requests.length, 1);
});

for (const succeeds of [true, false]) {
  test(`Form 4 retries a non-pending first-load failure once (${succeeds ? 'recovery' : 'failure'})`, async t => {
    const f = fixture(t, count => {
      if (count === 1 || !succeeds) throw new Error('unavailable');
      return snapshot('2026-10-28T12:00:00Z', 'ready');
    });
    f.mount();
    await flush();
    assert.equal(f.state().failed, true);
    assert.equal(f.nextDelay(), 60000);
    await f.advance(60000);
    assert.equal(f.requests.length, 2);
    assert.equal(f.nextDelay(), null);
    await f.advance(600000);
    await f.hidden(true);
    await f.hidden(false);
    assert.equal(f.requests.length, 2);
  });
}

test('Form 4 backs off repeated pending responses and cancels a prior ticker timer', async t => {
  const f = fixture(t, () => { throw new SnapshotPendingError(3); });
  f.mount();
  await flush();
  await f.advance(3000);
  assert.equal(f.nextDelay(), 6000);
  f.mount('AAPL');
  await flush();
  assert.equal(f.nextDelay(), 3000);
  const before = f.requests.length;
  f.unmount();
  await f.advance(600000);
  assert.equal(f.requests.length, before);
  assert.equal(f.requests.at(-1).signal.aborted, true);
});

test('Form 4 offers a retry once its single automatic retry has failed too, and the retry reads again', async t => {
  let fail = true;
  const f = fixture(t, () => { if (fail) throw new Error('upstream down'); return snapshot('2026-10-28T12:00:00Z', 'ready'); });
  f.mount();
  await flush();
  assert.equal(f.state().failed, true);
  assert.equal(f.nextDelay(), 60000);
  await f.advance(60000);
  assert.equal(f.requests.length, 2);
  assert.equal(f.nextDelay(), null);
  f.render('NVDA');
  const retry = f.lines().find(line => line.kind === 'error')?.action;
  assert.ok(retry, 'the error line carries a retry action');
  fail = false;
  retry.onClick();
  f.rerun();
  await flush();
  assert.equal(f.requests.length, 3);
  assert.equal(f.state().value.status, 'ready');
  f.render('NVDA');
  assert.equal(f.lines().some(line => line.kind === 'error'), false);
});

test('Form 4 stops waiting for a snapshot that stays pending and offers a retry that reads again', async t => {
  let pending = true;
  const f = fixture(t, () => { if (pending) throw new SnapshotPendingError(3); return snapshot('2026-10-28T12:00:00Z', 'ready'); });
  f.mount();
  await flush();
  f.render('NVDA');
  assert.equal(f.lines()[0].kind, 'loading');
  assert.equal(f.lines()[0].children, '正在加载 Form 4');
  await f.advance(120 * 60000);
  const reads = f.requests.length;
  assert.equal(f.nextDelay(), null);
  await f.hidden(true);
  await f.hidden(false);
  assert.equal(f.requests.length, reads);
  f.render('NVDA');
  const [line] = f.lines();
  assert.equal(line.kind, 'empty');
  assert.equal(line.children, 'Form 4 暂不可用');
  pending = false;
  line.action.onClick();
  f.rerun();
  await flush();
  assert.equal(f.requests.length, reads + 1);
  assert.equal(f.state().value.status, 'ready');
});
