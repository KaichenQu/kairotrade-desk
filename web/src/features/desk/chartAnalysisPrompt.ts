import { ui } from '../../i18n';
import { type Bar, barsToDailyText, barsToFocusText, isDailyPlus } from '../../lib/helpers';

// The desk's AI chart prompt. Its bytes feed the server chat cache key: tests/unit/chart-analysis-prompt.test.js pins them.
export function chartAnalysisPrompt({ bars, symbol, exchange, interval }: { bars: Bar[]; symbol: string; exchange: string; interval: string }): string {
  const ohlc = isDailyPlus(interval)
    ? barsToDailyText(bars, symbol, exchange, interval)
    : barsToFocusText(bars, symbol, exchange, interval);
  return ui(
    `# 中文价格结构研究\n标的：${exchange}:${symbol}，周期：${interval}。\n仅依据以下实际 OHLCV 数据分析趋势、关键价格位置、波动和判断失效条件。不要假设用户账户信息或执行任何交易。\n回答顶部保留两行以便解析：\n**Signal**: [LONG | SHORT | STAND ASIDE]\n**One-liner**: [不超过20字的中文判断]\n然后用中文给出市场结构、依据、关键观察位和下行情景。区分数据事实和推断，不要虚构新闻或财报。\nOHLCV：\n${ohlc}`,
    `# Price action research\nSymbol: ${exchange}:${symbol}. Interval: ${interval}.\nUse the OHLCV below to assess the trend, key price levels, volatility, and what would invalidate the setup. Do not assume access to the user's account or place any trades.\nBegin with two lines in this format:\n**Signal**: [LONG | SHORT | STAND ASIDE]\n**One-liner**: [Trading takeaway in 20 words or fewer]\nThen cover market structure, supporting evidence, key levels to watch, and downside scenarios in English. Separate facts from inferences and do not invent news or earnings.\nOHLCV:\n${ohlc}`,
  );
}
