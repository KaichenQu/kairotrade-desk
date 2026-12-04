import { getLang, ui, type Lang } from '../i18n';

// Bilingual copy per server error code. `zh` is present only for codes whose server message is one constant, and it is
// that Go string verbatim (tests/unit/error-copy.test.js checks internal/**/*.go), so the Chinese UI reads exactly what the
// server sent. Codes with several server messages carry `en` only and the Chinese UI keeps the server's own text.
type Copy = (lang: Lang) => string | undefined;

export const ERROR_COPY: Record<string, Copy> = {
  ANALYST_NOT_CONFIGURED: (lang) => ui('分析师评级服务尚未配置。', 'Analyst recommendations are not configured yet.', lang),
  AI_IMPORT_UNAVAILABLE: (lang) => ui('AI 导入暂不可用。', 'AI import is unavailable.', lang),
  AUTH_NOT_CONFIGURED: (lang) => ui('登录暂不可用。', 'Sign-in is unavailable.', lang),
  BODY_TOO_LARGE: (lang) => ui('请求内容过大。', 'The request is too large.', lang),
  CHAT_FAILED: (lang) => ui('研究请求未完成，请稍后重试。', 'The request did not finish. Try again later.', lang),
  CONNECTION_CANCELLED: (lang) => ui('连接请求已取消，请重新发起。', 'The connection request was cancelled. Start it again.', lang),
  CONNECTION_UNVERIFIED: (lang) => ui('未能验证此券商的只读投资账户连接，请重新授权。', 'The read-only investment account connection could not be verified. Authorize again.', lang),
  DISCLOSURES_OWNER_ONLY: (lang) => ui('请使用管理员刷新入口。', 'Use the admin refresh entry.', lang),
  DISCONNECT_UNCONFIRMED: (lang) => ui('授权服务暂时无法确认撤销，请稍后重试。', 'The authorization service could not confirm the revocation. Try again later.', lang),
  FEED_UNAVAILABLE: (lang) => ui('行情服务暂不可用。', 'Market data is unavailable.', lang),
  EXTERNAL_MODEL_FAILED: (lang) => ui('自带 API 请求失败，检查连接、模型和额度后重试', 'Your API request failed. Check the connection, model and balance, then retry.', lang),
  IMPORT_CONTENT_REQUIRED: (lang) => ui('请粘贴或上传要导入的内容。', 'Paste or upload the content to import.', lang),
  IMPORT_BUDGET_UNAVAILABLE: (lang) => ui('导入费用上限尚未配置。', 'The import cost limit is not configured yet.', lang),
  INSTITUTION_UNAVAILABLE: (lang) => ui('该券商暂未向本应用开放 Plaid 投资账户连接，可改用 SnapTrade。', 'This broker does not offer Plaid investment connections to this app yet. Try SnapTrade.', lang),
  INVALID_BAR_COUNT: (lang) => ui('K 线数量需要在 1–1000 之间。', 'The bar count must be between 1 and 1000.', lang),
  INVALID_BROKER: (lang) => ui('请选择支持的券商。', 'Choose a supported broker.', lang),
  INVALID_ENTRY_TYPE: (lang) => ui('请选择记录类型：观察、入场、离场或复盘。', 'Choose an entry type: observation, entry, exit or review.', lang),
  INVALID_MARKET: (lang) => ui('市场参数无效。', 'The market parameter is not valid.', lang),
  INVALID_OPTION_QUERY: (lang) => ui('请输入有效股票代码和 180 天内的到期日。', 'Provide a valid symbol and an expiry within the next 180 days.', lang),
  INVALID_STRATEGY_IMPORT: (lang) => ui('策略导入请求无效。', 'Check the script and the source fields.', lang),
  INVALID_STRATEGY_UPDATE: (lang) => ui('策略修改无效。', 'This change is not valid.', lang),
  INVALID_STREAM_TICKET: (lang) => ui('实时连接凭证已失效，请重新连接。', 'The live connection has expired. Reconnect.', lang),
  INVALID_TRANSLATION_INPUT: (lang) => ui('请提供翻译内容和目标语言。', 'Provide the text and a target language.', lang),
  INVALID_TRANSLATION_TARGET: (lang) => ui('请选择有效的目标语言。', 'Choose a valid target language.', lang),
  LOCAL_DISCONNECT_FAILED: (lang) => ui('暂时无法断开连接，请重试。', 'Cannot disconnect right now. Try again.', lang),
  LOCAL_OWNER_CONFLICT: (lang) => ui('此订阅已连接其他账号。', 'This subscription is connected to another account.', lang),
  LOCAL_STORAGE_UNAVAILABLE: (lang) => ui('本机连接暂不可用，请稍后重试。', 'The local connection is unavailable. Try again later.', lang),
  MANUAL_SIGNAL_LIMIT: (lang) => ui('手动信号存储已达上限，请先整理已有记录。', 'Manual signal storage is full. Clean up existing records first.', lang),
  MARKET_NOT_CONFIGURED: (lang) => ui('A股行业行情尚未配置。', 'A-share sector quotes are not configured yet.', lang),
  MCP_CONNECTION_FAILED: (lang) => ui('官方 MCP 暂时无法建立连接，请稍后重试。', 'The official MCP connection could not be established. Try again later.', lang),
  MCP_PUBLIC_AUTH_REQUIRED: (lang) => ui('官方 MCP 网关需要登录。', 'The official MCP gateway requires sign-in.', lang),
  NOTE_DELETE_FORBIDDEN: (lang) => ui('这条笔记无法删除。', 'This note cannot be deleted.', lang),
  OWNER_REQUIRED: (lang) => ui('请在当前工作台重新发起连接。', 'Start the connection again in this workspace.', lang),
  PROVIDER_UNAVAILABLE: (lang) => ui('暂时无法打开授权服务，请稍后重试。', 'The authorization service cannot be opened right now. Try again later.', lang),
  PROVIDER_UNCONFIGURED: (lang) => ui('券商连接暂不可用。', 'Broker connections are unavailable.', lang),
  PUBLIC_ORIGINS_REQUIRED: (lang) => ui('券商连接暂不可用。', 'Broker connections are unavailable.', lang),
  SEC_USER_AGENT_REQUIRED: (lang) => ui('申报数据尚未配置。', 'Filings are not configured yet.', lang),
  SIGN_IN_RATE_LIMITED: (lang) => ui('登录尝试过多，请稍后重试。', 'Too many sign-in attempts. Try again later.', lang),
  SIGN_IN_UNAVAILABLE: (lang) => ui('暂时无法发起登录，请稍后重试。', 'Cannot start sign-in right now. Try again later.', lang),
  STRATEGIES_UNAVAILABLE: (lang) => ui('策略暂不可用。', 'Strategies are temporarily unavailable.', lang),
  STRATEGY_FORBIDDEN: (lang) => ui('仅所有者可以修改策略。', 'Only the owner can do this.', lang),
  STRATEGY_IMPORT_BUSY: (lang) => ui('已有策略正在导入，请稍后再试。', 'Another import is running. Try again shortly.', lang),
  STRATEGY_NOT_FOUND: (lang) => ui('策略不存在。', 'This strategy does not exist.', lang),
  STREAM_TICKET_LIMIT: (lang) => ui('请稍后重新连接。', 'Reconnect in a moment.', lang),
  SYMBOL_NOT_FOUND: (lang) => ui('股票代码目录中没有该标的。', 'The ticker directory does not list this symbol.', lang),
  TARIFF_CALENDAR_MISSING: (lang) => ui('计费价目表尚未更新，请稍后再试。', 'The price list needs an update. Please try again later.', lang),
  TEXT_TOO_LONG: (lang) => ui('内容过长，无法整段翻译。', 'The text is too long to translate in one piece.', lang),
  TRANSLATION_UNAVAILABLE: (lang) => ui('翻译暂时不可用，请稍后重试。', 'Translation is temporarily unavailable. Try again later.', lang),
  UNTRUSTED_ORIGIN: (lang) => ui('连接请求必须来自当前工作台。', 'Connection requests must come from this workspace.', lang),
  // Several server messages (or one built at runtime): English only.
  ANALYST_UNAVAILABLE: (lang) => lang === 'en' ? 'Analyst recommendations are temporarily unavailable.' : undefined,
  ACCOUNTING_PENDING: (lang) => lang === 'en' ? 'Credits are being reconciled. Do not resubmit yet.' : undefined,
  AUTH_REQUIRED: (lang) => lang === 'en' ? 'Sign in to the workspace first.' : undefined,
  CREDITS_UNAVAILABLE: (lang) => lang === 'en' ? 'Credits are temporarily unavailable. Please try again later.' : undefined,
  INVALID_ATTEMPT: (lang) => lang === 'en' ? 'The authorization session has expired. Connect again.' : undefined,
  INVALID_INPUT: (lang) => lang === 'en' ? 'Check the input and try again.' : undefined,
  INVALID_MODEL_SETTINGS: (lang) => lang === 'en' ? 'Your API settings are incomplete or invalid.' : undefined,
  INVALID_PRICE_ACTION: (lang) => lang === 'en' ? 'The OHLC bars are not valid.' : undefined,
  INVALID_SYMBOL: (lang) => lang === 'en' ? 'Provide a valid symbol.' : undefined,
  LOCAL_PROVIDER_DISABLED: (lang) => lang === 'en' ? 'Local plan use is disabled.' : undefined,
  LOCAL_PROVIDER_FORBIDDEN: (lang) => lang === 'en' ? 'Subscriptions only work on a signed-in local server.' : undefined,
  LOCAL_PROVIDER_UNAVAILABLE: (lang) => lang === 'en' ? 'The subscription connection is unavailable. Check it and try again.' : undefined,
};

const CJK = /\p{Script=Han}/u;
export const unreachable = () => ui('服务暂时无法连接', 'The service is temporarily unreachable');

// The UI copy for a server failure. Chinese UI: the server text (for mapped codes it equals `zh`), else `zh`. English UI:
// a server message that is already English, else the mapped English copy. Otherwise a generic line by status
// (0 = no HTTP status, e.g. a failure frame inside a stream).
export function errorMessage(code: unknown, serverText: unknown, status: number): string {
  const copy = typeof code === 'string' && Object.prototype.hasOwnProperty.call(ERROR_COPY, code) ? ERROR_COPY[code] : undefined;
  const server = typeof serverText === 'string' ? serverText : '';
  if (getLang() === 'zh') {
    const zh = server || copy?.('zh');
    if (zh) return zh;
  } else if (server && !CJK.test(server)) return server;
  else {
    const english = copy?.('en');
    if (english) return english;
  }
  return status >= 500 || status === 0 ? unreachable() : ui(`请求失败（HTTP ${status}）`, `Request failed (HTTP ${status})`);
}

// Copy owned by single features; strings kept as each feature showed them before the shared map existed.
export const REDEEM_COPY: Record<string, () => string> = {
  REDEEM_INVALID: () => ui('兑换码无效', 'This code is invalid'),
  REDEEM_NOT_APPLICABLE: () => ui('当前已是 Max，无需兑换 Pro', 'Max is active; a Pro code is not needed'),
  REDEEM_USED: () => ui('兑换码已使用', 'This code has already been used'),
  REDEEM_RATE_LIMITED: () => ui('尝试过于频繁，请稍后再试', 'Too many attempts. Try again later'),
};

// Stable codes internal/localmodel sends (localmodel.go status, oauth.go connect/disconnect). AUTH_REQUIRED is the 401
// workspace sign-in; a 200 status without a subscription is LOCAL_SIGN_IN_REQUIRED.
export const LOCAL_MODEL_COPY: Record<string, () => string> = {
  LOCAL_PROVIDER_DISABLED: () => ui('本机订阅功能未启用。', 'Local plan use is disabled.'),
  AUTH_REQUIRED: () => ui('请先登录 KairoTrade。', 'Sign in to KairoTrade first.'),
  LOCAL_SIGN_IN_REQUIRED: () => ui('先登录本机订阅账号再连接', 'Sign in to your local subscription first, then connect.'),
  SIGN_IN_RATE_LIMITED: () => ui('登录尝试过于频繁，请稍后再试。', 'Too many sign-in attempts. Try again later.'),
  LOCAL_STORAGE_UNAVAILABLE: () => ui('本机凭据存储不可用。', 'Local credential storage is unavailable.'),
  SIGN_IN_UNAVAILABLE: () => ui('无法发起登录。', 'Cannot start sign-in.'),
  LOCAL_DISCONNECT_FAILED: () => ui('暂时无法断开连接，请重试。', 'Cannot disconnect right now. Try again.'),
};

// Operator-facing model failures (missing or rejected server key, provider balance) get neutral research copy.
export const MODEL_UNAVAILABLE_CODES = ['MODEL_UNCONFIGURED', 'MODEL_AUTH_FAILED', 'MODEL_PROVIDER_BALANCE', 'MODEL_NOT_FOUND'];
