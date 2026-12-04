const { test, expect } = require('@playwright/test');
const { mockPreviewAccount } = require('./helpers/preview-account');

const first = Date.parse('2026-11-19T18:00:00Z');
const next = Date.parse('2026-11-20T18:00:00Z');

async function openIndices(page, lang = 'en', time = first) {
  await mockPreviewAccount(page);
  await page.addInitScript(lang => localStorage.setItem('ab-lang', lang), lang);
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await page.clock.setSystemTime(time);
}

const refresh = async (page, time) => {
  await page.clock.setFixedTime(time);
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
};

async function mockIndexFeed(page, time) {
  const prices = { SPY: 512.34, QQQ: 432.19, DIA: 382.67, IWM: 218.47, 'MES=F': 5900 };
  const requests = [];
  const feed = { prices, requests, now: time, barTime: null, missing: [] };
  async function rows(route, type) {
    const { now, barTime, missing } = feed;
    const params = new URL(route.request().url()).searchParams;
    const symbols = params.get('symbols').split(',');
    requests.push({ type, symbols, now });
    return Object.fromEntries(symbols.filter(symbol => prices[symbol] != null && !missing.includes(symbol)).map(symbol => {
      const price = prices[symbol];
      const barEnd = (barTime ?? now) / 1000;
      return [symbol, type === 'quote'
        ? { price, prevClose: price - 1, asOf: new Date(now).toISOString() }
        : { timestamp: [barEnd - 300, barEnd], close: [price - .25, price], previousClose: price - 1 }];
    }));
  }
  await page.route('**/api/quotes?*', async route => route.fulfill({ json: { quotes: await rows(route, 'quote') } }));
  await page.route('**/api/spark?*', async route => {
    const range = new URL(route.request().url()).searchParams.get('range');
    return route.fulfill({ json: await rows(route, range) });
  });
  return feed;
}

test('the home strip keeps IWM in the refresh on other tabs and dates a retained IWM quote across sessions', async ({ page }) => {
  await openIndices(page);
  const feed = await mockIndexFeed(page, first);
  const { prices, requests } = feed;
  await page.goto('/?market=indices');
  const strip = page.getByRole('group', { name: 'Major indices' });
  const iwm = strip.locator('[data-depth-symbol="IWM"]');
  const spy = strip.locator('[data-depth-symbol="SPY"]');
  await expect(iwm.locator('.ui-stat-spark svg')).toBeVisible();
  await expect(iwm.locator('.ui-stat-value')).toHaveText('218.47');
  await expect(iwm.locator('.mh-index-status')).toHaveCount(0);
  await page.getByRole('button', { name: 'Futures', exact: true }).click();
  await expect(page.locator('.rw-market-table tbody')).toContainText('5,900.00');

  feed.now = first + 160_000;
  prices.SPY = 513;
  await refresh(page, feed.now);
  await expect(spy.locator('.ui-stat-value')).toHaveText('513.00');
  await expect(iwm.locator('.ui-stat-value')).toHaveText('218.47');
  await expect(iwm.locator('.mh-index-status')).toHaveCount(0);
  expect(requests.filter(request => request.now === feed.now).flatMap(request => request.symbols)).toContain('IWM');

  // The next session's feed has nothing for IWM yet, so the card keeps the last observation and dates it.
  feed.now = next;
  prices.SPY = 521;
  feed.missing = ['IWM'];
  await refresh(page, feed.now);
  await expect(spy.locator('.ui-stat-value')).toHaveText('521.00');
  await expect(iwm.locator('.ui-stat-value')).toHaveText('218.47');
  await expect(iwm.locator('.ui-stat-change')).toHaveText('+0.46%');
  await expect(iwm.locator('.ui-stat-spark svg')).toBeVisible();
  await expect(iwm.getByText('As of Nov 19, 2026', { exact: true })).toBeVisible();
  await expect(iwm.locator('time')).toHaveAttribute('datetime', new Date(first).toISOString());

  const batches = requests.filter(request => request.now === next);
  expect(batches.map(batch => batch.type)).toEqual(expect.arrayContaining(['quote', '1d']));
  expect(batches.filter(batch => batch.type === '1d').flatMap(batch => batch.symbols)).toContain('IWM');

  feed.now = next + 160_000;
  feed.missing = [];
  prices.IWM = 226;
  await refresh(page, feed.now);
  await expect(iwm.locator('.ui-stat-value')).toHaveText('226.00');
  await expect(iwm.locator('.mh-index-status')).toHaveCount(0);
});

test.describe('same New York date', () => {
  test.use({ timezoneId: 'Asia/Kolkata', viewport: { width: 320, height: 900 } });

  for (const [lang, indices, futures, stripName, observedLabel] of [
    ['en', 'Indices', 'Futures', 'Major indices', 'As of 10:00 AM ET'],
    ['zh', '指数', '期货', '主要指数', '截至美东 10:00'],
  ]) {
    test(`the home strip dates four held intraday bars and clears the lag after rejoining (${lang})`, async ({ page }) => {
      const observed = Date.parse('2026-11-19T15:00:00Z');
      const fetchedAt = observed + 60_000;
      await openIndices(page, lang, fetchedAt);
      const feed = await mockIndexFeed(page, fetchedAt);
      feed.barTime = observed;
      await page.goto('/?market=indices');
      const strip = page.getByRole('group', { name: stripName });
      const iwm = strip.locator('[data-depth-symbol="IWM"]');
      const spy = strip.locator('[data-depth-symbol="SPY"]');
      const status = strip.locator('.mh-index-status');
      await expect(strip.locator('.ui-stat-spark svg')).toHaveCount(4);
      await expect(iwm.locator('.ui-stat-spark svg')).toBeVisible();
      await expect(iwm.locator('.ui-stat-value')).toHaveText('218.47');
      await expect(status).toHaveCount(0);
      const firstFuturesRequest = feed.requests.length;
      await page.getByRole('button', { name: futures, exact: true }).click();
      const table = page.locator('.rw-market-table tbody');
      await expect(table).toContainText('5,900.00');

      feed.now = observed + 30 * 60_000;
      feed.prices.SPY = 513;
      await refresh(page, feed.now);
      await expect(spy.locator('.ui-stat-value')).toHaveText('513.00');
      await expect(status).toHaveCount(0);

      feed.now = Date.parse('2026-11-19T18:00:00Z');
      feed.prices['MES=F'] = 5901;
      await refresh(page, feed.now);
      await expect(table).toContainText('5,901.00');
      const heldBatches = feed.requests.filter(request => request.now === feed.now && request.type === '1d');
      expect(heldBatches.flatMap(batch => batch.symbols)).toEqual(expect.arrayContaining(['SPY', 'QQQ', 'DIA', 'MES=F']));
      await expect(strip.locator('.ui-stat-value')).toHaveText(['513.00', '432.19', '382.67', '218.47']);
      await expect(strip.locator('.ui-stat-spark svg')).toHaveCount(4);
      await expect(status).toHaveText(Array(4).fill(observedLabel));
      expect(await status.evaluateAll(times => times.map(time => time.dateTime))).toEqual(Array(4).fill(new Date(observed).toISOString()));
      const iwmTime = iwm.locator('time');
      await expect(iwmTime).toHaveText(observedLabel);
      await expect(iwmTime).toHaveAttribute('datetime', new Date(observed).toISOString());
      await expect(iwmTime).toBeInViewport();
      expect(await iwmTime.evaluate(el => {
        const range = document.createRange();
        range.selectNodeContents(el);
        const text = range.getBoundingClientRect();
        const tile = el.closest('.ui-stat').getBoundingClientRect();
        return text.left >= tile.left && text.right <= tile.right && text.bottom <= tile.bottom;
      })).toBe(true);

      feed.now = Date.parse('2026-11-19T20:30:00Z');
      feed.barTime = null;
      feed.prices.SPY = 519;
      feed.prices.IWM = 223;
      await refresh(page, feed.now);
      await expect(spy.locator('.ui-stat-value')).toHaveText('519.00');
      await expect(iwm.locator('.ui-stat-value')).toHaveText('223.00');
      await expect(status).toHaveCount(0);
      const batches = feed.requests.filter(request => request.now === feed.now);
      expect(batches.filter(batch => batch.type === '1d').flatMap(batch => batch.symbols)).toContain('IWM');
      expect(feed.requests.slice(firstFuturesRequest).flatMap(batch => batch.symbols)).not.toContain('VTI');

      await page.getByRole('button', { name: indices, exact: true }).click();
      await expect(iwm.locator('.ui-stat-value')).toHaveText('223.00');
      await expect(iwm.locator('.mh-index-status')).toHaveCount(0);
    });

    test(`the home strip dates equally lagging quote fallbacks (${lang})`, async ({ page }) => {
      const asOf = '2026-11-19T15:00:00.000Z';
      const fetchedAt = '2026-11-19T15:01:00.000Z';
      const prices = { SPY: 512.34, QQQ: 432.19, DIA: 382.67, IWM: 218.47 };
      const quoteRequests = [];
      await openIndices(page, lang, Date.parse(fetchedAt));
      await page.clock.setFixedTime(fetchedAt);
      await page.route('**/api/quotes?*', route => {
        const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
        quoteRequests.push(symbols);
        const quotes = Object.fromEntries(symbols.filter(symbol => prices[symbol] != null).map(symbol => {
          const price = prices[symbol];
          const prevClose = price - 1;
          return [symbol, { price, prevClose, changePct: 100 / prevClose, asOf, fetchedAt, stale: false }];
        }));
        return route.fulfill({ json: { quotes, pending: [], retryAfterSeconds: 60 } });
      });
      const intradayRequests = [];
      await page.route('**/api/spark?*', route => {
        const params = new URL(route.request().url()).searchParams;
        const pending = params.get('symbols').split(',');
        if (params.get('range') === '1d') intradayRequests.push(pending);
        return route.fulfill({ json: { _snapshot: { pending, retryAfterSeconds: 60, fetchedAt: null, stale: false } } });
      });
      await page.goto('/?market=indices');
      const strip = page.getByRole('group', { name: stripName });
      const status = strip.locator('.mh-index-status');
      const tiles = strip.locator('.ui-stat');
      await expect(tiles.locator('.ui-stat-value')).toHaveText(Object.values(prices).map(price => price.toFixed(2)));
      await expect(status).toHaveCount(0);
      const initialQuoteRequests = quoteRequests.length;
      expect(quoteRequests.flat().filter(symbol => Object.hasOwn(prices, symbol)).sort()).toEqual(Object.keys(prices).sort());

      const refreshBatches = [];
      for (const [time, showTime] of [
        ['2026-11-19T15:30:00.000Z', false],
        ['2026-11-19T19:00:00.000Z', true],
        ['2026-11-19T23:00:00.000Z', true],
      ]) {
        const beforeRefresh = intradayRequests.length;
        const response = page.waitForResponse(response => response.url().includes('/api/spark?') &&
          new URL(response.url()).searchParams.get('range') === '1d');
        await refresh(page, time);
        await (await response).finished();
        const batches = intradayRequests.slice(beforeRefresh);
        expect(batches).toHaveLength(1);
        expect(batches[0]).toEqual(expect.arrayContaining(Object.keys(prices)));
        refreshBatches.push(batches[0]);
        if (showTime) {
          await expect(status).toHaveText(Array(4).fill(observedLabel));
          expect(await status.evaluateAll(times => times.map(time => time.dateTime))).toEqual(Array(4).fill(asOf));
        } else {
          await expect(status).toHaveCount(0);
        }
      }

      await expect(strip.locator('.ui-stat-spark svg')).toHaveCount(0);
      await expect(tiles.locator('.ui-stat-value')).toHaveText(Object.values(prices).map(price => price.toFixed(2)));
      expect(quoteRequests).toHaveLength(initialQuoteRequests);
      expect(refreshBatches).toEqual(Array(3).fill(refreshBatches[0]));
    });
  }
});

test('a quote pickup time does not give an undated price an as-of date', async ({ page }) => {
  await openIndices(page);
  await page.route('**/api/spark?*', route => route.fulfill({ json: {} }));
  await page.route('**/api/quotes?*', route => {
    const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
    return route.fulfill({ json: { quotes: symbols.includes('IWM') ? {
      IWM: { price: 218.47, prevClose: 217.47, fetchedAt: new Date(first).toISOString() },
    } : {} } });
  });
  await page.goto('/?market=indices');
  const iwm = page.getByRole('group', { name: 'Major indices' }).locator('[data-depth-symbol="IWM"]');
  await expect(iwm.locator('.ui-stat-value')).toHaveText('218.47');
  await expect(iwm.getByText('Quote time unavailable', { exact: true })).toBeVisible();
  await expect(iwm.locator('time')).toHaveCount(0);
});

// A phone's tiles share row tracks (ui.css); the status line is a part of its own and never draws over the spark.
test('on a phone a dated quote keeps its status line under the spark', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openIndices(page);
  const feed = await mockIndexFeed(page, first);
  await page.goto('/?market=indices');
  const iwm = page.getByRole('group', { name: 'Major indices' }).locator('[data-depth-symbol="IWM"]');
  await expect(iwm.locator('.ui-stat-spark svg')).toBeVisible();
  feed.now = next;
  feed.missing = ['IWM'];
  await refresh(page, feed.now);
  await expect(iwm.getByText('As of Nov 19, 2026', { exact: true })).toBeVisible();
  await expect(iwm.locator('.ui-stat-spark svg')).toBeVisible();
  const [spark, status, tile] = await Promise.all([iwm.locator('.ui-stat-spark'), iwm.locator('.mh-index-status'), iwm].map(part => part.boundingBox()));
  expect(status.y, 'the status starts below the spark').toBeGreaterThanOrEqual(spark.y + spark.height - 0.5);
  expect(status.y + status.height, 'the status stays inside its tile').toBeLessThanOrEqual(tile.y + tile.height + 0.5);
});
