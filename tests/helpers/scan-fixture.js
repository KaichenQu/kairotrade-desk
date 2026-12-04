// /api/scan fixture: the design mock's sample rows, levels computed with the mock's lv() formulas and rounded to `decimals`.
const CANDIDATES = [
  {"ticker":"JOBY","name":"Joby Aviation","setup":"A","sources":["momentum"],"price":9.84,"changePct":9.1,"rvol":5.2,"entry":9.98,"noChase":10.49,"stop":9.2,"r":0.78,"rPct":7.82,"target1":11.54,"maxHoldDays":5,"flags":[],"decimals":2,"quality":"B","catalyst":null,"riskFlags":[],"comment":"放量突破三周平台，收在日内高位，量比全场最高。"},
  {"ticker":"TTEK","name":"Tetra Tech","setup":"A","sources":["momentum"],"price":40.12,"changePct":5.8,"rvol":3.4,"entry":40.37,"noChase":41.58,"stop":38.49,"r":1.88,"rPct":4.66,"target1":44.13,"maxHoldDays":5,"flags":[],"decimals":2,"quality":"A","catalyst":null,"riskFlags":[],"comment":"跳空后全天站稳 VWAP，回调幅度小，结构干净。"},
  {"ticker":"RIOT","name":"Riot Platforms","setup":"A","sources":["momentum"],"price":12.61,"changePct":7.4,"rvol":2.9,"entry":12.81,"noChase":13.66,"stop":11.62,"r":1.19,"rPct":9.29,"target1":15.2,"maxHoldDays":5,"flags":["wide_stop"],"decimals":2,"quality":"C","catalyst":null,"riskFlags":["止损距离超过 8%"],"comment":"日内振幅大，止损距离超过 8%，仓位要相应缩小。"},
  {"ticker":"PATH","name":"UiPath","setup":"A","sources":["momentum","sma_reclaim"],"price":14.22,"changePct":4.6,"rvol":2.6,"entry":14.32,"noChase":14.79,"stop":13.6,"r":0.72,"rPct":5.03,"target1":15.76,"maxHoldDays":5,"flags":["earnings"],"decimals":2,"quality":"B","catalyst":"财报在 7 天内","riskFlags":[],"comment":"重新站上 10 日线并放量，财报在 7 天内。"},
  {"ticker":"GRAB","name":"Grab Holdings","setup":"A","sources":["momentum"],"price":4.87,"changePct":4.3,"rvol":2.1,"entry":4.91,"noChase":5.065,"stop":4.67,"r":0.24,"rPct":4.89,"target1":5.39,"maxHoldDays":5,"flags":[],"decimals":3,"quality":"B","catalyst":null,"riskFlags":[],"comment":"低价股，量能刚过门槛，突破前高才有效。"},
  // A five-letter ticker with three badges (the 390 px wrap case) and a 12 % R whose stop and 2R target sit past both axis ends.
  {"ticker":"GOOGL","name":"Alphabet","setup":"A","sources":["momentum","sma_reclaim"],"price":281.4,"changePct":3.9,"rvol":2,"entry":282.1,"noChase":290.6,"stop":271.5,"r":10.6,"rPct":3.76,"target1":303.3,"maxHoldDays":5,"flags":["earnings","minute_aggregate"],"decimals":2,"quality":"A","catalyst":"财报在 7 天内","riskFlags":[],"comment":"今日 K 线由分钟线合成，量比按合成值计算。"},
  {"ticker":"SOUN","name":"SoundHound AI","setup":"A","sources":["momentum"],"price":10.18,"changePct":8.2,"rvol":1.9,"entry":10.31,"noChase":10.84,"stop":9.07,"r":1.24,"rPct":12.03,"target1":12.79,"maxHoldDays":5,"flags":["wide_stop"],"decimals":2,"quality":"C","catalyst":null,"riskFlags":["止损距离超过 8%"],"comment":"止损距离超过 10%，价位条两端超出刻度。"},
  {"ticker":"CSCO","name":"Cisco Systems","setup":"B","sources":["sma_reclaim"],"price":71.4,"changePct":1.2,"rvol":1.6,"entry":71.69,"noChase":72.93,"stop":69.22,"r":2.47,"rPct":3.45,"target1":76.62,"maxHoldDays":15,"flags":[],"decimals":2,"quality":"A","catalyst":null,"riskFlags":[],"comment":"多头排列，开盘在 10 日线下方，盘中收回。"},
  {"ticker":"TJX","name":"TJX Companies","setup":"B","sources":["sma_reclaim"],"price":128.9,"changePct":0.9,"rvol":1.3,"entry":129.53,"noChase":131.5,"stop":125.65,"r":3.88,"rPct":3,"target1":137.29,"maxHoldDays":15,"flags":[],"decimals":2,"quality":"B","catalyst":null,"riskFlags":[],"comment":"趋势完整，量能一般，等突破今日高点确认。"},
  {"ticker":"WMT","name":"Walmart","setup":"B","sources":["sma_reclaim"],"price":98.6,"changePct":0.7,"rvol":1.1,"entry":99.05,"noChase":100.35,"stop":96.5,"r":2.55,"rPct":2.57,"target1":104.15,"maxHoldDays":15,"flags":["earnings"],"decimals":2,"quality":"B","catalyst":"财报在 7 天内","riskFlags":[],"comment":"回踩 10 日线后收回，财报在 7 天内。"},
];

const SCAN = {
  date: '2026-11-11', phase: 'final', generatedAt: '2026-11-11T21:20:04Z',
  dates: ['2026-11-11', '2026-11-10', '2026-11-07'],
  feed: 'delayed_sip',
  optionsFlow: { enabled: false },
  commentModel: 'kairo-high',
  candidates: CANDIDATES,
  excluded: [{ ticker: 'HES', reason: 'locked' }, { ticker: 'CTLT', reason: 'locked' }],
  excludedCounts: { locked: 2 },
};

// The run for a requested date: that date when it is listed, else the nearest earlier one, as the API answers.
const servedDate = date => (date ? SCAN.dates.find(listed => listed <= date) ?? SCAN.dates.at(-1) : SCAN.date);

// Answers every /api/scan request with `respond(url)` (default: SCAN for the served date) and records the requested dates.
async function mockScan(page, respond = url => ({ json: { ...SCAN, date: servedDate(url.searchParams.get('date')) } })) {
  const dates = [];
  await page.route('**/api/scan*', route => {
    const url = new URL(route.request().url());
    dates.push(url.searchParams.get('date'));
    return route.fulfill(respond(url));
  });
  return dates;
}

module.exports = { SCAN, mockScan };
