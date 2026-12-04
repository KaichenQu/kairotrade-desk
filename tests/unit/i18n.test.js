const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const ts = require('../../web/node_modules/typescript');

const root = path.resolve(__dirname, '../../web/src');
const cjk = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}\u3000-\u303f\uff01-\uffef]/u;

// Exact source data and parser patterns. Keep every reader-facing string in a bilingual call.
const allowed = {
  // Normalize labels supplied by research output.
  "components/AnalysisChart.tsx": [
    "/阻力|高点|resistance|high/i",
    "/支撑|低点|support|low/i",
    "/短期|中期|强/g",
  ],
  // The API unit for payrolls is ten thousand people.
  "components/OfficialMarketData.tsx": [
    "万人",
  ],
  // Recognize headings in research output.
  "components/ResearchAnswer.tsx": [
    "/^(当前结论|结论|判断|核心判断|Summary|Conclusion|Assessment)$/i",
    "/关键(价位|位置)|Key levels/i",
    "/确认|失效|下一步|Confirmation|Invalidation|Next steps/i",
  ],
  // Parse price columns, currencies and ranges from Markdown.
  "lib/analysisChart.ts": [
    "/^(?:价格|价位|关键价位|参考价|目标价|区域|价格区域|关键位置|price|price level|level)$/i",
    "/[*`,$￥¥]/g",
    "/^(\\d+(?:\\.\\d+)?)\\s*(?:[-–—~～至]\\s*(\\d+(?:\\.\\d+)?))?$/",
  ],
  // Parse verdict and direction from research output.
  "lib/helpers.ts": [
    "\\*\\*\\s*[:：]\\s*(.+)",
    "/LONG|做多/",
    "/SHORT|做空/",
    "/FLATTEN|平仓/",
    "/no trade|wait|skip|观望|不交易|空仓/",
    "/\\blong\\b|做多|买入|买/",
    "/\\bshort\\b|做空|卖出|卖/",
  ],
  // Detect portfolio questions in either language.
  "lib/questionSymbols.ts": [
    "/持仓(?!量)|组合|账户|资产|余额|我的|portfolio|account|balance|my\\s/i",
  ],
  // Trim punctuation from extracted URLs.
  "lib/researchMarkdown.ts": [
    "/[：，。；、！？”’）]+$/",
    "/^(?:💬\\s*.+\\sSays|📚\\s*知识依据(?:\\s*\\(Sources\\))?|Sources)$/i",
  ],
  // Parse Chinese and English trade-plan input.
  "lib/tradePlan.ts": [
    "/(买入|卖出|做多|做空|入场|止损|止盈|目标)|(stop\\s+loss|take\\s+profit|buy|sell|long|short|entry|stop|sl|tp|target|r)(?![a-z0-9.!-]*[a-z0-9])|([a-z][a-z0-9.!-]*)|([+−-]?(?:\\d+(?:\\.\\d*)?|\\.\\d+)(?:e[+-]?\\d+)?)/gi",
    "/[、。]/g",
  ],
  // Trim punctuation after a stripped provider name.
  "lib/vendorNeutral.ts": [
    "/^[\\s:：·–-]+/",
    "/\\b(?:Finnhub|Yahoo(?: Finance)?|Quiver(?: Quantitative|Quant)?|SEC(?: EDGAR)?|EDGAR|BLS|CFTC|FINRA|FRED|Alpaca|SnapTrade|Reuters|CNBC|TradingView|Forex ?Factory|Kalshi|Polymarket|StockTwits|Reddit|AI-Trader|ai4trade)\\b|雅虎财经|路透社?|美国证券交易委员会|美国劳工统计局|商品期货交易委员会/gi",
  ],
};

function* sourceFiles(dir) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const file = path.join(dir, entry.name);
    if (entry.isDirectory()) yield* sourceFiles(file);
    else if (/\.[cm]?[jt]sx?$/.test(entry.name)) yield file;
  }
}

function isI18nChinese(node, source) {
  if (source.fileName !== 'i18n.ts' || !ts.isPropertyAssignment(node) || node.name.getText(source) !== 'zh') return false;
  const table = node.parent.parent;
  const declaration = ts.isAsExpression(table) ? table.parent : table;
  return ts.isVariableDeclaration(declaration) && declaration.name.getText(source) === 'I18N';
}

function isLocalizedCall(node) {
  return ts.isCallExpression(node) && ts.isIdentifier(node.expression)
    && ['ui', 'text'].includes(node.expression.text) && node.arguments.length >= 2;
}

test('web copy declares both languages', () => {
  const violations = [];
  const unused = new Set(Object.entries(allowed).flatMap(([file, values]) => values.map(value => `${file}\0${value}`)));
  for (const file of sourceFiles(root)) {
    const relative = path.relative(root, file).split(path.sep).join('/');
    const source = ts.createSourceFile(relative, fs.readFileSync(file, 'utf8'), ts.ScriptTarget.Latest, true);
    function visit(node, chinese = false) {
      const literal = ts.isStringLiteralLike(node) || ts.isJsxText(node) || ts.isTemplateLiteralToken(node) || ts.isRegularExpressionLiteral(node);
      if (literal && !chinese && cjk.test(node.text)) {
        const value = node.text.trim();
        if (allowed[relative]?.includes(value)) unused.delete(`${relative}\0${value}`);
        else {
          const { line } = source.getLineAndCharacterOfPosition(node.getStart(source));
          violations.push(`${relative}:${line + 1}: ${JSON.stringify(value)}`);
        }
      }
      if (isLocalizedCall(node)) {
        visit(node.arguments[0], true);
        node.arguments.slice(1).forEach(argument => visit(argument));
      } else {
        ts.forEachChild(node, child => visit(child, chinese || isI18nChinese(node, source)));
      }
    }
    visit(source);
  }
  assert.deepEqual(violations, [], violations.join('\n'));
  assert.deepEqual([...unused], [], 'Remove unused entries from the source data allowlist.');
});
