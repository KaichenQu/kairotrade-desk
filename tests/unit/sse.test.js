const { test, mock } = require('node:test');
const assert = require('node:assert/strict');
const { loadTs } = require('./load-ts');
const { readSSE, StreamInterruptedError } = loadTs(require('node:path').resolve(__dirname, '../../web/src/lib/sse.ts'), { '../i18n': { ui: zh => zh } });

const enc = new TextEncoder();
// A response whose body is fed chunk by chunk; `close` ends it, `error` aborts it.
function stream(chunks = []) {
  let controller;
  const body = new ReadableStream({ start(c) { controller = c; chunks.forEach(chunk => c.enqueue(enc.encode(chunk))); } });
  return { response: new Response(body), push: chunk => controller.enqueue(enc.encode(chunk)), close: () => controller.close() };
}
const collect = () => { const events = []; return { events, onEvent: payload => events.push(payload) }; };

test('frames split across chunks are reassembled and [DONE] ends the stream', async () => {
  const { response } = stream(['data: {"te', 'xt":"a"}\n', '\ndata: {"text":"b"}\r\n\r\nda', 'ta: [DONE]\n\n']);
  const { events, onEvent } = collect();
  await readSSE(response, onEvent);
  assert.deepEqual(events, ['{"text":"a"}', '{"text":"b"}']);
});

test('multi-line data fields join with a newline and comment frames are not events', async () => {
  const { response } = stream([': keep-alive\n\n', 'data: one\ndata: two\n\n', ': again\n\ndata: [DONE]\n\n']);
  const { events, onEvent } = collect();
  await readSSE(response, onEvent);
  assert.deepEqual(events, ['one\ntwo']);
});

test('a stream that ends without [DONE] throws StreamInterruptedError after delivering what arrived', async () => {
  const { response, close, push } = stream(['data: {"text":"partial"}\n\n']);
  push('data: {"text":"cut"}');
  close();
  const { events, onEvent } = collect();
  await assert.rejects(readSSE(response, onEvent), StreamInterruptedError);
  assert.deepEqual(events, ['{"text":"partial"}', '{"text":"cut"}']);
});

test('an idle stream is aborted after idleMs, and keep-alive comments postpone that', async () => {
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    const { response, push } = stream([]);
    const { onEvent } = collect();
    let settled = null;
    const pending = readSSE(response, onEvent, { idleMs: 45000 }).then(() => (settled = 'done'), error => (settled = error));
    const flush = () => new Promise(resolve => setImmediate(resolve));
    mock.timers.tick(30000);
    push(': keep-alive\n\n');
    await flush();
    mock.timers.tick(30000); // 60 s in total but only 30 s since the last chunk
    await flush();
    assert.equal(settled, null);
    mock.timers.tick(15000);
    await pending;
    assert.ok(settled instanceof StreamInterruptedError);
  } finally { mock.timers.reset(); }
});

test('a caller abort rejects with the abort reason, not as an interrupted stream', async () => {
  const { response } = stream(['data: {"text":"a"}\n\n']);
  const controller = new AbortController();
  const { onEvent } = collect();
  const pending = readSSE(response, () => controller.abort(), { signal: controller.signal });
  await assert.rejects(pending, error => error.name === 'AbortError');
});

test('an error thrown by onEvent stops the read and propagates', async () => {
  const { response } = stream(['data: boom\n\n', 'data: [DONE]\n\n']);
  await assert.rejects(readSSE(response, () => { throw new Error('bad frame'); }), /bad frame/);
});

test('event names are delivered with their payload, and absent names are undefined', async () => {
  const { response } = stream(['event: segment\ndata: {"role":"bull"}\n\n', 'data: plain\n\n', 'event: done\n\n']);
  const seen = [];
  await readSSE(response, (payload, event) => seen.push([payload, event]));
  assert.deepEqual(seen, [['{"role":"bull"}', 'segment'], ['plain', undefined]]);
});

test('an event: done frame without data ends the stream cleanly', async () => {
  const { response } = stream(['event: segment\ndata: a\n\nevent: done\n\n', 'event: segment\ndata: after\n\n']);
  const { events, onEvent } = collect();
  await readSSE(response, onEvent);
  assert.deepEqual(events, ['a']);
});

test('a stream without event: done or [DONE] still throws StreamInterruptedError', async () => {
  const { response, close } = stream(['event: verdict\ndata: {}\n\n']);
  close();
  await assert.rejects(readSSE(response, () => undefined), StreamInterruptedError);
});

test('event names survive chunk boundaries', async () => {
  const { response } = stream(['eve', 'nt: seg', 'ment\r\nda', 'ta: x\r\n\r\nevent: do', 'ne\r\n\r\n']);
  const seen = [];
  await readSSE(response, (payload, event) => seen.push([payload, event]));
  assert.deepEqual(seen, [['x', 'segment']]);
});
