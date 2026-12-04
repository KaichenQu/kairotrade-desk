import { KEYS, readRaw, writeRaw } from './lib/storage';

export const I18N = {
  en: {
    tabLive: "Chart",
    scrScreener: "Stock Screener",
    newsTitle: "News Flash",
    analyzeLive: "INSTANT ANALYSIS",
    stopBtn: "STOP",
    liveAnalysisEmpty: "No analysis yet; load a chart, then run Instant analysis.",
    ohlcPlaceholder: "e.g.\nTime     Open   High   Low    Close  Vol\n09:30   4512   4528   4508   4521   1.2M\n09:35   4521   4535   4518   4530   890K",
    analyzing: "Analyzing…",
    clearBtn: "Clear Conversation",
    roleYou: "You",
    translateBtn: "Translate",
    showOriginal: "Show original",
    translating: "Translating…",
    translateErr: "Translation failed",
    confirmClear: "Clear the conversation? This cannot be undone.",
    panelTitle: "Live Analysis",
    chatErr: "Chat failed",
    signalsTitle: "Recent Signals",
    dockLog: "AI Log",
    dockReasoning: "Reasoning",
    dockHistory: "History",
    topUpNow: "Add funds",
    outOfPips: "Insufficient balance",
    outOfPipsDesc: "Available balance {balance}; this request needs {need}.",
    cancel: "Cancel",
    loading: "Loading…",
    closeBtn: "Close",
  },
  zh: {
    tabLive: "K 线研究",
    scrScreener: "选股表",
    newsTitle: "新闻速递",
    analyzeLive: "即时分析",
    stopBtn: "停止",
    liveAnalysisEmpty: "暂无分析，加载 K 线后运行即时分析",
    ohlcPlaceholder: "例如：\n时间     开盘   最高   最低   收盘   量\n09:30   4512   4528   4508   4521   1.2M",
    analyzing: "分析中…",
    clearBtn: "清空对话",
    roleYou: "你",
    translateBtn: "翻译",
    showOriginal: "显示原文",
    translating: "翻译中…",
    translateErr: "翻译失败",
    confirmClear: "清空对话？清空后无法恢复。",
    panelTitle: "实时分析",
    chatErr: "聊天失败",
    signalsTitle: "最近信号",
    dockLog: "AI 日志",
    dockReasoning: "推理",
    dockHistory: "历史",
    topUpNow: "钱包充值",
    outOfPips: "余额不足",
    outOfPipsDesc: "可用余额 {balance}，本次请求需要 {need}。",
    cancel: "取消",
    loading: "加载中…",
    closeBtn: "关闭",
  },
} as const;

export type Lang = keyof typeof I18N;
export type I18nKey = keyof (typeof I18N)['en'];

function storedLanguage(): Lang {
  return readRaw(KEYS.lang) === 'zh' ? 'zh' : 'en';
}
let _lang: Lang = storedLanguage();

export function getLang(): Lang { return _lang; }
export function languageTag(): 'zh-CN' | 'en' { return _lang === 'zh' ? 'zh-CN' : 'en'; }
if (typeof document !== 'undefined') document.documentElement.lang = languageTag();
export function setLang(l: Lang) {
  _lang = l === 'zh' ? 'zh' : 'en';
  writeRaw(KEYS.lang, _lang); // Session language still changes without storage.
  document.documentElement.lang = languageTag();
}
export function ui(zh: string, en: string, lang: Lang = _lang): string { return lang === 'zh' ? zh : en; }
export function t(key: I18nKey): string {
  return (I18N[_lang] as Record<string, string>)[key] || (I18N.en as Record<string, string>)[key] || key;
}
