'use strict';
const { describe, it } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');

class LoginRequiredError extends Error {}
class ApiError extends Error { constructor(message, status = 0) { super(message); this.status = status; } }
class SnapshotPendingError extends Error {}
let respond = async () => ({ status: 404, ok: false });
let calls = [];
// Mirrors apiJSON: a non-ok answer throws ApiError with its status, anything else passes through.
async function apiJSON(path, init, options) {
  calls.push({ path, init, options });
  const response = await respond(path);
  if (!response.ok) throw new ApiError('failed', response.status);
  return response.json();
}
const stubs = {
  './apiOrigin': { apiJSON, ApiError, SnapshotPendingError },
  './accountAccess': { LoginRequiredError },
};

function load(file) {
  return loadTs(path.join(__dirname, '../../web/src/lib', file), { ...stubs, get './futuresContracts'() { return load('futuresContracts.ts'); } });
}
const { normalizeCalendar, normalizeCot, nextEvent, countdownParts, cotRoot, fetchCalendar, fetchCot } = load('marketEvents.ts');

const ev = (id, time, extra = {}) => ({ id, name: '消费者物价指数', nameEn: 'CPI', source: 'ForexFactory', time, impact: 'high', url: 'https://www.forexfactory.com/calendar', forecast: '0.3%', previous: '0.2%', ...extra });

describe('market events helpers', () => {
  it('picks the earliest event strictly after now', () => {
    const events = normalizeCalendar({ events: [ev('c', '2026-10-24T00:00:00Z'), ev('a', '2026-10-22T00:00:00Z'), ev('b', '2026-10-23T00:00:00Z')] }).events;
    const now = Date.parse('2026-10-23T00:00:00Z');
    assert.equal(nextEvent(events, now).id, 'c');
    assert.equal(nextEvent(events, now - 1).id, 'b');
    assert.equal(nextEvent(events, Date.parse('2026-11-01T00:00:00Z')), null);
    assert.equal(nextEvent([], now), null);
  });

  it('splits a countdown with floor and never goes negative', () => {
    assert.deepEqual(countdownParts((2 * 60 + 14) * 60000 + 59999), { days: 0, hours: 2, minutes: 14 });
    assert.deepEqual(countdownParts((27 * 60 + 5) * 60000), { days: 1, hours: 3, minutes: 5 });
    assert.deepEqual(countdownParts(-5000), { days: 0, hours: 0, minutes: 0 });
  });

  it('maps equity-index futures to the COT root in every symbol form', () => {
    for (const s of ['MES1!', 'CME_MINI:ES1!', 'ES2!']) assert.equal(cotRoot(s), 'ES', s);
    for (const s of ['MNQ1!', 'NQ2!', 'CME_MINI:NQ1!']) assert.equal(cotRoot(s), 'NQ', s);
    for (const s of ['NVDA', 'CL1!', 'YM1!', '', null, undefined]) assert.equal(cotRoot(s), null, String(s));
  });

  it('marks rows of the feed the backend flags as unofficial, and only those', () => {
    const feed = { id: 'calendar', name: 'ForexFactory', label: 'ForexFactory（非官方）', unofficial: true };
    const out = normalizeCalendar({ source: feed, events: [ev('ff', '2026-10-24T12:30:00Z'), ev('bls', '2026-10-25T12:30:00Z', { source: 'BLS' })] });
    assert.deepEqual(out.events.map(e => [e.id, e.unofficial]), [['ff', true], ['bls', false]]);
    assert.equal(normalizeCalendar({ source: { name: 'ForexFactory', unofficial: false }, events: [ev('ff', '2026-10-24T12:30:00Z')] }).events[0].unofficial, false);
  });

  it('drops malformed calendar rows and keeps the stale flag', () => {
    const out = normalizeCalendar({ stale: true, updatedAt: 'x', events: [ev('ok', '2026-10-24T12:30:00Z', { nameEn: '' }), ev('', '2026-10-24T12:30:00Z'), ev('bad-time', 'nope'), ev('bad-src', '2026-10-24T12:30:00Z', { source: '' }), null, 3] });
    assert.deepEqual(out.events.map(e => e.id), ['ok']);
    assert.equal(out.events[0].nameEn, '消费者物价指数');
    assert.equal(out.events[0].time, Date.parse('2026-10-24T12:30:00Z'));
    assert.equal(out.stale, true);
    assert.deepEqual(normalizeCalendar(null).events, []);
  });

  it('keeps ForexFactory and official rows, ignores extra fields, reads status stale and empty partial bodies', () => {
    const out = normalizeCalendar({ status: 'stale', updatedAt: '2026-10-23T00:00:00Z', events: [ev('ff', '2026-10-24T12:30:00Z'), ev('bls', '2026-10-25T12:30:00Z', { source: 'BLS', impact: 'medium' })] });
    assert.deepEqual(out.events.map(e => [e.id, e.source, e.impact]), [['ff', 'ForexFactory', 'high'], ['bls', 'BLS', 'medium']]);
    assert.equal(out.events[0].forecast, undefined);
    assert.deepEqual(out.events.map(e => e.unofficial), [false, false]);
    assert.equal(out.stale, true);
    const weekend = normalizeCalendar({ status: 'partial', stale: false, events: [], updatedAt: null });
    assert.deepEqual(weekend, { events: [], updatedAt: '', stale: false, partial: true, warnings: [] });
  });

  it('marks each row of a mixed partial feed from its own source and keeps the warnings', () => {
    const out = normalizeCalendar({
      status: 'ready', stale: false, updatedAt: '2026-10-24T06:40:08Z',
      warnings: ['ForexFactory nextweek 日程未取得。', '', 3],
      source: { id: 'calendar', name: 'US economic calendar', officialSources: { BLS: ['https://www.bls.gov/schedule/news_release/cpi.htm'], FOMC: [] }, includesUnofficial: true },
      events: [ev('ff', '2026-10-24T12:30:00Z'), ev('bls', '2026-10-25T12:30:00Z', { source: 'BLS' }), ev('fomc', '2026-10-28T18:00:00Z', { source: 'FOMC' })],
    });
    assert.deepEqual(out.events.map(e => [e.id, e.unofficial]), [['ff', true], ['bls', false], ['fomc', false]]);
    assert.deepEqual(out.warnings, ['ForexFactory nextweek 日程未取得。']);
    assert.equal(out.partial, true);
    assert.equal(out.stale, false);
    const complete = normalizeCalendar({ status: 'ready', events: [ev('ff', '2026-10-24T12:30:00Z')] });
    assert.equal(complete.partial, false);
    assert.deepEqual(complete.warnings, []);
  });

  it('drops malformed COT rows and orders newest first', () => {
    const row = (date, net, netChange) => ({ date, nonCommercialLong: 10, nonCommercialShort: 4, net, netChange });
    const out = normalizeCot({ symbol: 'ES', market: 'E-MINI S&P 500', source: { id: 'cot', name: 'CFTC Commitments of Traders', url: 'https://publicreporting.cftc.gov' }, status: 'ready', stale: false, reports: [row('2026-10-06', 1, 1), row('2026-10-13', 2, 1), row('bad', 3, 3), row('2026-10-20', 'x', 1), row('2026-10-27', 5, NaN)] });
    assert.deepEqual(out.reports.map(r => r.date), ['2026-10-13', '2026-10-06']);
    assert.equal('source' in out, false);
    assert.equal(normalizeCot({ status: 'stale', reports: [] }).stale, true);
    assert.deepEqual(normalizeCot(undefined).reports, []);
  });

  it('reads 404, 503 and sign-in-required as empty, rethrows other failures, and passes data through', async () => {
    respond = async () => ({ status: 404, ok: false });
    assert.equal(await fetchCalendar(), null);
    respond = async () => ({ status: 503, ok: false });
    assert.equal(await fetchCot('ES'), null);
    respond = async () => { throw new LoginRequiredError(); };
    assert.equal(await fetchCalendar(), null);
    respond = async () => { throw new Error('network down'); };
    await assert.rejects(fetchCalendar(), /network down/);
    respond = async () => { throw new SnapshotPendingError(); };
    assert.equal(await fetchCot('ES'), null);
    respond = async () => { throw new ApiError('timeout', 0); };
    await assert.rejects(fetchCalendar(), /timeout/);
    let seen = '';
    respond = async path => { seen = path; return { status: 200, ok: true, json: async () => ({ reports: [] }) }; };
    assert.deepEqual((await fetchCot('NQ')).reports, []);
    assert.equal(seen, '/api/cot?symbol=NQ');
    await fetchCalendar(7);
    assert.equal(seen, '/api/calendar?days=7');
  });

  it('reads through apiJSON, so every wait is bounded, with the caller signal and no sign-in prompt', async () => {
    calls = [];
    respond = async () => ({ status: 200, ok: true, json: async () => ({ reports: [] }) });
    const controller = new AbortController();
    await fetchCot('ES', controller.signal);
    assert.equal(calls.length, 1);
    assert.equal(calls[0].init.signal, controller.signal);
    assert.deepEqual(calls[0].options, { signIn: false });
  });
});
