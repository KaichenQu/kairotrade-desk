const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const ts = require('../../web/node_modules/typescript');

const root = path.resolve(__dirname, '../../web/src');
const cjk = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}\u3000-\u303f\uff01-\uffef]/u;

// Exact source data and parser patterns. Keep every reader-facing string in a bilingual call.
const allowed = {
  // The standalone reconnect screen has no app bundle. Its stored Chinese preference gates both labels.
  "public/offline.js": ["暂时离线", "重新连接"],
  // Normalize labels supplied by research output.
  "src/components/AnalysisChart.tsx": [
    "/阻力|高点|resistance|high/i",
    "/支撑|低点|support|low/i",
    "/短期|中期|强/g",
  ],
  // Recognize headings in research output.
  "src/components/ResearchAnswer.tsx": [
    "/^(当前结论|结论|判断|核心判断|Summary|Conclusion|Assessment)$/i",
    "/关键(价位|位置)|Key levels/i",
    "/确认|失效|下一步|Confirmation|Invalidation|Next steps/i",
  ],
  // Parse price columns, currencies and ranges from Markdown.
  "src/lib/analysisChart.ts": [
    "/^(?:价格|价位|关键价位|参考价|目标价|区域|价格区域|关键位置|price|price level|level)$/i",
    "/[*`,$￥¥]/g",
    "/^(\\d+(?:\\.\\d+)?)\\s*(?:[-–—~～至]\\s*(\\d+(?:\\.\\d+)?))?$/",
  ],
  // Parse verdict and direction from research output.
  "src/lib/helpers.ts": [
    "\\*\\*\\s*[:：]\\s*(.+)",
    "/LONG|做多/",
    "/SHORT|做空/",
    "/FLATTEN|平仓/",
    "/no trade|wait|skip|观望|不交易|空仓/",
    "/\\blong\\b|做多|买入|买/",
    "/\\bshort\\b|做空|卖出|卖/",
  ],
  // Detect portfolio questions in either language.
  "src/lib/questionSymbols.ts": [
    "/持仓(?!量)|组合|账户|资产|余额|我的|portfolio|account|balance|my\\s/i",
  ],
  // Trim punctuation from extracted URLs.
  "src/lib/researchMarkdown.ts": [
    "/[：，。；、！？”’）]+$/",
    "/^(?:💬\\s*.+\\sSays|📚\\s*知识依据(?:\\s*\\(Sources\\))?|Sources)$/i",
  ],
  // Parse Chinese and English trade-plan input.
  "src/lib/tradePlan.ts": [
    "/(买入|卖出|做多|做空|入场|止损|止盈|目标)|(stop\\s+loss|take\\s+profit|buy|sell|long|short|entry|stop|sl|tp|target|r)(?![a-z0-9.!-]*[a-z0-9])|([a-z][a-z0-9.!-]*)|([+−-]?(?:\\d+(?:\\.\\d*)?|\\.\\d+)(?:e[+-]?\\d+)?)/gi",
    "/[、。]/g",
  ],
  // Match provider names, Chinese credit lines and full-width punctuation around them.
  "src/lib/vendorNeutral.ts": [
    "/^[\\s:：·–-]+/",
    "/\\b(?:Finnhub|Yahoo(?: Finance)?|Quiver(?: Quantitative|Quant)?|Alpaca|SnapTrade|Reuters|CNBC|TradingView|Forex ?Factory|Kalshi|Polymarket|StockTwits|Reddit|AI-Trader|ai4trade)\\b|雅虎财经|路透社?/gi",
    "/\\b(?:SEC(?: EDGAR)?|EDGAR|BLS|CFTC|FINRA|FRED)\\b|美国证券交易委员会|美国劳工统计局|商品期货交易委员会/g",
    "/\\s*[（(]\\s*(?:Sources?|来源|数据来源|消息来源)\\s*[:：][^)）]*[)）]|(?:^|(?<=[。.!?！？]))\\s*(?:Sources?|来源|数据来源|消息来源)\\s*[:：][^\\n]*$/gm",
    ")(?=\\s*(?:$|[.,;:!?。，；：！？)）]))",
    ")\\s*[:：]\\s*|\\s*[（(]\\s*(?:",
    ")\\s*[)）]|",
  ],
};

const web = path.dirname(root);
const compilerOptions = { target: ts.ScriptTarget.ESNext, jsx: ts.JsxEmit.Preserve, allowJs: true, skipLibCheck: true };
const i18nFile = path.join(root, 'i18n.ts');

function* sourceFiles(dir) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const file = path.join(dir, entry.name);
    if (entry.isDirectory()) yield* sourceFiles(file);
    else if (/\.(?:[cm]?[jt]sx?|[ch]ss|html|webmanifest)$/.test(entry.name)) yield file;
  }
}

function isScript(file) { return /\.[cm]?[jt]sx?$/.test(file); }
function unwrap(node) {
  while (node && (ts.isParenthesizedExpression(node) || ts.isAsExpression(node) || ts.isSatisfiesExpression(node))) node = node.expression;
  return node;
}

function isLocalizedCall(node, checker) {
  if (!ts.isCallExpression(node) || node.arguments.length < 2 || !ts.isIdentifier(node.expression)) return false;
  const symbol = checker.getSymbolAtLocation(node.expression);
  if (!symbol) return false;
  if (symbol.flags & ts.SymbolFlags.Alias) {
    const target = checker.getAliasedSymbol(symbol);
    return target.name === 'ui' && target.declarations?.some(declaration => declaration.getSourceFile().fileName === i18nFile);
  }
  if (node.expression.text !== 'text') return false;
  const declaration = symbol.valueDeclaration;
  if (!declaration) return false;
  if (ts.isVariableDeclaration(declaration)) {
    // Settings binds the form's language explicitly before passing the translator to its sections.
    const fn = unwrap(declaration.initializer);
    if (!fn || !ts.isArrowFunction(fn) || !isLocalizedCall(fn.body, checker)) return false;
    return fn.parameters.length === 2 && fn.parameters.every((parameter, i) => fn.body.arguments[i]?.getText() === parameter.name.getText());
  }
  const parameter = ts.isBindingElement(declaration) ? declaration.parent.parent : declaration;
  if (!ts.isParameter(parameter)) return false;
  const signature = checker.getTypeAtLocation(node.expression).getCallSignatures()[0];
  return signature?.parameters.length === 2
    && signature.parameters.every((param, index) =>
      param.name === ['zh', 'en'][index] && checker.getTypeOfSymbolAtLocation(param, node).flags & ts.TypeFlags.String)
    && Boolean(signature.getReturnType().flags & ts.TypeFlags.String);
}

// Allow only the copy itself. An expression interpolated inside a template gets checked independently.
function literalParts(node) {
  if (ts.isConditionalExpression(node)) {
    const branches = [literalParts(unwrap(node.whenTrue)), literalParts(unwrap(node.whenFalse))];
    return branches.every(parts => parts.length) ? branches.flat() : [];
  }
  if (ts.isStringLiteralLike(node)) return node.text.trim() ? [node] : [];
  if (ts.isTemplateExpression(node)) {
    const fragments = [node.head, ...node.templateSpans.map(span => span.literal)];
    return fragments.some(part => part.text.trim()) ? fragments : [];
  }
  return [];
}

function chineseLocale(node, checker) {
  node = unwrap(node);
  if (!node) return false;
  if (ts.isStringLiteralLike(node)) return /^zh(?:-|$)/i.test(node.text);
  if (ts.isArrayLiteralExpression(node)) return node.elements.some(element => chineseLocale(element, checker));
  if (ts.isIdentifier(node)) {
    const declaration = checker.getSymbolAtLocation(node)?.valueDeclaration;
    const initial = declaration && ts.isVariableDeclaration(declaration) && unwrap(declaration.initializer);
    return Boolean(initial && ts.isStringLiteralLike(initial) && chineseLocale(initial, checker));
  }
  return false;
}

function formatterLocale(node) {
  if ((!ts.isCallExpression(node) && !ts.isNewExpression(node)) || !ts.isPropertyAccessExpression(node.expression)) return;
  const { expression, name } = node.expression;
  if (/^toLocale(?:Date|Time)?String$/.test(name.text) ||
      (ts.isIdentifier(expression) && expression.text === 'Intl' && /^(?:DateTimeFormat|NumberFormat|RelativeTimeFormat|ListFormat|Collator)$/.test(name.text)))
    return node.arguments?.[0];
}

function tableOf(source) {
  if (source.fileName !== i18nFile) return;
  for (const statement of source.statements) {
    if (!ts.isVariableStatement(statement)) continue;
    for (const declaration of statement.declarationList.declarations) {
      if (declaration.name.getText(source) === 'I18N') return unwrap(declaration.initializer);
    }
  }
}

function scanScript(source, checker, checkLiteral, report) {
  const translated = new Set();
  const table = tableOf(source);
  if (table && ts.isObjectLiteralExpression(table)) {
    const keys = {};
    for (const lang of ['zh', 'en']) {
      const group = table.properties.find(property => ts.isPropertyAssignment(property) && property.name.getText(source) === lang);
      keys[lang] = new Set();
      const copy = group && unwrap(group.initializer);
      if (!copy || !ts.isObjectLiteralExpression(copy)) {
        report(table, `I18N.${lang} must declare its copy`);
        continue;
      }
      for (const property of copy.properties) {
        if (!ts.isPropertyAssignment(property) || !ts.isStringLiteralLike(property.initializer) || !property.initializer.text.trim()) {
          report(property, `I18N.${lang} needs a non-empty literal`);
          continue;
        }
        keys[lang].add(property.name.getText(source));
        if (lang === 'zh') translated.add(property.initializer);
      }
    }
    for (const key of new Set([...keys.zh, ...keys.en])) {
      if (!keys.zh.has(key) || !keys.en.has(key)) report(table, `I18N key missing in one language: ${key}`);
    }
  }
  function visit(node) {
    if (isLocalizedCall(node, checker)) {
      const chinese = literalParts(unwrap(node.arguments[0]));
      const english = literalParts(unwrap(node.arguments[1]));
      if (chinese.some(part => cjk.test(part.text)) && english.some(part => part.text.trim()) && !english.some(part => cjk.test(part.text))) {
        chinese.forEach(part => translated.add(part));
      }
    }
    const locale = formatterLocale(node);
    if (locale && chineseLocale(locale, checker))
      report(locale, 'Formatter hardcodes Chinese locale');
    const literal = ts.isStringLiteralLike(node) || ts.isJsxText(node) || ts.isTemplateLiteralToken(node) || ts.isRegularExpressionLiteral(node);
    if (literal && !translated.has(node)) checkLiteral(node.text, node);
    ts.forEachChild(node, visit);
  }
  visit(source);
}

function decodeHtml(value) {
  return value.replace(/&#(x[\da-f]+|\d+);?/gi, (_, digits) => {
    const code = /^x/i.test(digits) ? parseInt(digits.slice(1), 16) : Number(digits);
    return code <= 0x10ffff ? String.fromCodePoint(code) : '';
  });
}

function scanAsset(file, source, checkLiteral) {
  if (file.endsWith('.css')) {
    const code = source.replace(/\/\*[\s\S]*?\*\//g, '');
    for (const match of code.matchAll(/\bcontent\s*:\s*([^;{}]*)/gi)) {
      checkLiteral(match[1].replace(/\\([\da-f]{1,6})\s?/gi, (escape, digits) => {
        const value = parseInt(digits, 16);
        return value <= 0x10ffff ? String.fromCodePoint(value) : escape;
      }));
    }
  } else if (file.endsWith('.html')) {
    const code = source.replace(/<!--[\s\S]*?-->/g, '');
    for (const match of code.matchAll(/<style\b[^>]*>([\s\S]*?)<\/style>/gi)) scanAsset('inline.css', match[1], checkLiteral);
    for (const match of code.matchAll(/<script\b[^>]*>([\s\S]*?)<\/script>/gi)) checkLiteral(match[1]);
    checkLiteral(decodeHtml(code.replace(/<(style|script)\b[^>]*>[\s\S]*?<\/\1>/gi, '')));
  } else {
    JSON.parse(source, (_key, value) => { if (typeof value === 'string') checkLiteral(value); return value; });
  }
}

function guard(files, exceptions = {}, overrides = new Map()) {
  const host = ts.createCompilerHost(compilerOptions);
  const readFile = host.readFile.bind(host);
  host.readFile = file => overrides.get(file) ?? readFile(file);
  const program = ts.createProgram(files.filter(isScript), compilerOptions, host);
  const checker = program.getTypeChecker();
  const violations = [];
  const unused = [];
  for (const file of files) {
    const relative = path.relative(web, file).split(path.sep).join('/');
    const counts = new Map((exceptions[relative] || []).map(value => [value, 1]));
    const source = program.getSourceFile(file);
    const report = (node, message) => {
      const line = node && source ? ':' + (source.getLineAndCharacterOfPosition(node.getStart(source)).line + 1) : '';
      violations.push(`${relative}${line}: ${message}`);
    };
    const checkLiteral = (text, node) => {
      if (!cjk.test(text)) return;
      const value = text.trim();
      if (counts.get(value) > 0) counts.set(value, counts.get(value) - 1);
      else report(node, JSON.stringify(value));
    };
    if (source) scanScript(source, checker, checkLiteral, report);
    else scanAsset(file, host.readFile(file), checkLiteral);
    for (const [value, count] of counts) if (count) unused.push(`${relative}: ${value}`);
  }
  return { violations, unused };
}

test('web copy declares both languages', () => {
  const files = [...sourceFiles(root), ...sourceFiles(path.join(web, 'public')), path.join(web, 'index.html')];
  const { violations, unused } = guard(files, allowed);
  assert.deepEqual(violations, [], violations.join('\n'));
  assert.deepEqual(unused, [], 'Remove unused entries from the source data allowlist.');
});

const fixture = path.join(root, 'planted-guard-violation.tsx');
const fixtures = [
  ['lookalike translator', fixture, 'const text = (s: string, n: number) => s.slice(0, n); text("纯中文", 10);', /纯中文/],
  ['shadowed imported translator', fixture, 'import { ui } from "./i18n"; function f(ui: Function) { ui("纯中文", "English"); }', /纯中文/],
  ['empty English', fixture, 'import { ui } from "./i18n"; ui("纯中文", "");', /纯中文/],
  ['unknown English expression', fixture, 'import { ui } from "./i18n"; let bad: string; ui("纯中文", bad);', /纯中文/],
  ['Chinese in a template substitution', fixture, 'import { ui } from "./i18n"; ui(`标题 ${log("纯中文")}`, "Title");', /纯中文/],
  ['second copy of an allowed literal', fixture, 'const unit = "万人"; const copy = <span>万人</span>;', /万人/, { 'src/planted-guard-violation.tsx': ['万人'] }],
  ['Chinese shell metadata', path.join(web, 'index.html'), '<title>&#20013;&#25991;</title>', /中文/],
  ['Chinese public JavaScript', path.join(web, 'public/planted-guard-violation.js'), 'document.title = "纯中文";', /纯中文/],
  ['Chinese CSS generated content', path.join(root, 'planted-guard-violation.css'), 'label::after { content: "\\4e2d\\6587"; }', /中文/],
  ['hardcoded formatter locale', fixture, 'new Intl.DateTimeFormat("zh-CN", { month: "long" });', /hardcodes Chinese locale/],
  ['I18N parity and empty copy', i18nFile, 'const I18N = { zh: { title: "标题", prompt: "提示" }, en: { title: "" } };', /non-empty literal[\s\S]*key missing/],
];
for (const [name, file, source, expected, exceptions] of fixtures) {
  test(`copy guard rejects ${name}`, () => {
    const { violations, unused } = guard([file], exceptions, new Map([[file, source]]));
    assert.match(violations.join('\n'), expected);
    assert.deepEqual(unused, []);
  });
}
