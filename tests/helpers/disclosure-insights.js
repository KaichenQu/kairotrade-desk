// UI fixture statistics for the small, dated row sets in disclosures.spec.js.
// Aggregation and date-window correctness are covered by the Go market tests.
function disclosureInsights(dataset, rows, symbol) {
  const buys = rows.filter(row => row.action === 'buy').length;
  const sells = rows.filter(row => row.action === 'sell').length;
  const direction = buys === sells ? '买卖笔数相同' : buys > sells ? '买入笔数较多' : '卖出笔数较多';
  const tickers = [...new Set(rows.map(row => row.ticker))].map(ticker => {
    const matches = rows.filter(row => row.ticker === ticker);
    const buyEvents = matches.filter(row => row.action === 'buy').length;
    const sellEvents = matches.filter(row => row.action === 'sell').length;
    const actorCount = new Set(matches.map(row => row.actor).filter(Boolean)).size;
    // Off-exchange rows carry no interpretation, as the server sends them.
    return { ticker, buyEvents, sellEvents, totalEvents: matches.length, actorCount,
      ...(dataset === 'offexchange' ? {} : { interpretation: `买入 ${buyEvents} 笔、卖出 ${sellEvents} 笔，涉及 ${actorCount} 位申报主体。` }) };
  });
  return {
    version: 1, dataset, symbol,
    window: dataset === 'offexchange'
      ? { basis: 'source_page_period', sourcePeriod: '来源标注昨日' }
      : { basis: 'transaction_date', days: 30, startDate: '2026-09-18', endDate: '2026-10-17' },
    summary: { buyEvents: buys, sellEvents: sells },
    coverage: { eligibleRows: rows.length, missingDateRows: 0, excludedFutureRows: 0 },
    cards: [
      { id: 'direction', title: '样本买卖笔数', value: direction, detail: `买入 ${buys} 笔 · 卖出 ${sells} 笔`, tone: 'neutral' },
      { id: 'coverage', title: '样本范围', value: `${rows.length} 笔`, detail: '', tone: 'neutral' },
      { id: 'lag', title: '披露时间', value: '核对交易日期', detail: '', tone: 'neutral' },
    ],
    tickers,
    sources: [{ label: '披露数据', url: `https://www.quiverquant.com/${{congress:'congresstrading',insiders:'insiders',offexchange:'darkpool'}[dataset]}/` },
      ...(dataset === 'congress' ? [{ label: '美国参议院财务披露规则', url: 'https://www.ethics.senate.gov/public/index.cfm/financialdisclosure' }] : [])],
  };
}
module.exports = { disclosureInsights };
