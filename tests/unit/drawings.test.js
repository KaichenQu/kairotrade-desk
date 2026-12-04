'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');
const model = loadTs(path.join(__dirname, '../../web/src/features/desk/drawings/model.ts'));
const { barTimes, barStep, timeToLogical, logicalToTime, magnetPrice, translate, fibPrice, shape, hitShape, parseDrawings } = model;

const at = iso => Date.parse(iso) / 1000;
// Two sessions of 5m bars with the overnight gap between them, as the feed returns them.
const fiveMinute = [
  ...Array.from({ length: 12 }, (_, index) => ({ t: at('2026-10-12T13:30:00Z') + index * 300 })),
  ...Array.from({ length: 12 }, (_, index) => ({ t: at('2026-10-13T13:30:00Z') + index * 300 })),
];
// Daily bars carry the first intraday time of each date; Monday to Friday, then the next Monday.
const daily = ['2026-10-12', '2026-10-13', '2026-10-14', '2026-10-15', '2026-10-16', '2026-10-19'].map(day => ({ t: at(`${day}T13:30:00Z`) }));
const near = (actual, expected, epsilon = 1e-9) => assert.ok(Math.abs(actual - expected) < epsilon, `${actual} != ${expected}`);

test('a time between two bars interpolates between their indexes, also across the overnight gap', () => {
  const times = barTimes(fiveMinute, false), step = barStep(times, 300);
  assert.equal(step, 300);
  near(timeToLogical(at('2026-10-12T13:32:30Z'), times, step), 0.5);
  near(timeToLogical(times[5], times, step), 5);
  const overnight = (times[11] + times[12]) / 2;
  near(timeToLogical(overnight, times, step), 11.5);
  assert.equal(logicalToTime(11.5, times, step), overnight);
});

test('times past the last bar and before the first extrapolate by the bar step', () => {
  const times = barTimes(fiveMinute, false), step = barStep(times, 300);
  near(timeToLogical(times[23] + 900, times, step), 26);
  assert.equal(logicalToTime(26, times, step), times[23] + 900);
  near(timeToLogical(times[0] - 600, times, step), -2);
  assert.equal(logicalToTime(-2, times, step), times[0] - 600);
});

test('daily bars count from their UTC date and skip the weekend', () => {
  const times = barTimes(daily, true), step = barStep(times, 86400);
  assert.equal(times[0], at('2026-10-12T00:00:00Z'));
  assert.equal(step, 86400);
  // Friday to Monday is one bar on the daily axis.
  near(timeToLogical(at('2026-10-19T00:00:00Z'), times, step), 5);
  near(timeToLogical(at('2026-10-17T12:00:00Z'), times, step), 4.5);
  near(timeToLogical(at('2026-10-20T00:00:00Z'), times, step), 6);
});

test('a point placed on 5m keeps its time and price through daily and back', () => {
  const intraday = barTimes(fiveMinute, false), days = barTimes(daily, true);
  const point = { t: logicalToTime(15, intraday, barStep(intraday, 300)), price: 212.5 };
  // On daily the 13 Oct 13:45 point falls inside the 13 Oct bar.
  const onDaily = timeToLogical(point.t, days, barStep(days, 86400));
  assert.ok(onDaily > 1 && onDaily < 2, String(onDaily));
  // The stored point is only projected, so switching back maps it to the same bar.
  near(timeToLogical(point.t, intraday, barStep(intraday, 300)), 15);
  // A daily bar time placed on the daily chart projects onto 5m between the bars around that midnight.
  const midnight = logicalToTime(2, days, barStep(days, 86400));
  const onFive = timeToLogical(midnight, intraday, barStep(intraday, 300));
  assert.ok(onFive > 23, String(onFive));
  assert.equal(logicalToTime(onFive, intraday, barStep(intraday, 300)), midnight);
});

test('a single bar steps by the period length, not a day', () => {
  const times = barTimes(fiveMinute.slice(0, 1), false);
  assert.equal(barStep(times, 300), 300);
  near(timeToLogical(times[0] + 900, times, barStep(times, 300)), 3);
  assert.equal(barStep(barTimes(daily.slice(0, 1), true), 86400), 86400);
});

test('magnet, translate and fibonacci prices', () => {
  assert.equal(magnetPrice(203.2, { open: 200, high: 205, low: 199, close: 203 }), 203);
  assert.equal(magnetPrice(204.6, { open: 200, high: 205, low: 199, close: 203 }), 205);
  const times = barTimes(fiveMinute, false), step = barStep(times, 300);
  const moved = translate([{ t: times[2], price: 100 }, { t: times[23] + 600, price: 110 }], 3, -5, times, step);
  assert.deepEqual(moved, [{ t: times[5], price: 95 }, { t: times[23] + 1500, price: 105 }]);
  const points = [{ t: 0, price: 100 }, { t: 1, price: 200 }];
  assert.equal(fibPrice(points, 0), 200);
  assert.equal(fibPrice(points, 1), 100);
  near(fibPrice(points, 0.618), 138.2);
});

test('shapes and hit tests', () => {
  const channel = shape('channel', [{ x: 0, y: 100 }, { x: 100, y: 0 }, { x: 50, y: 90 }], 400);
  assert.deepEqual(channel.segments[1], [0, 140, 100, 40]);
  assert.equal(hitShape(channel, 50, 70, 6), 'body');
  assert.equal(hitShape(channel, 100, 1, 6), 1);
  assert.equal(hitShape(channel, 300, 300, 6), null);
  const ray = shape('ray', [{ x: 10, y: 10 }, { x: 20, y: 10 }], 400);
  assert.ok(ray.segments[0][2] > 400);
  const fib = shape('fib', [{ x: 10, y: 200 }, { x: 60, y: 100 }], 400);
  assert.equal(fib.labels.length, 8);
  assert.equal(fib.labels[0].y, 100);
  assert.equal(fib.labels[6].y, 200);
  assert.deepEqual(shape('hline', [{ x: 30, y: 50 }], 400).segments, [[0, 50, 400, 50]]);
});

test('stored drawings keep only well-formed items', () => {
  const good = { id: 'a', tool: 'trend', points: [{ t: 1, price: 2 }, { t: 3, price: 4 }] };
  assert.deepEqual(parseDrawings([good, { id: 'b', tool: 'trend', points: [{ t: 1, price: 2 }] }, { id: 'c', tool: 'pen', points: [] }, null]), [good]);
  assert.deepEqual(parseDrawings('x'), []);
});
