import { useCallback, useEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { Link } from "react-router-dom";
import { LIVE_BACKOFF, fetchNews, SnapshotPendingError } from "../lib/api";
import { apiURL } from "../lib/apiOrigin";
import { getLang, ui, type Lang } from "../i18n";
import { neutralLabel, withoutAttribution } from "../lib/vendorNeutral";
import { KEYS, readRaw, writeJSON } from "../lib/storage";
import { useVisibleInterval } from "../lib/useVisibleInterval";
import { ChevronDown, Info } from "lucide-react";
import { Section } from "./ui/Section";
import { StateLine } from "./ui/StateLine";

interface NewsFlashProps {
  t: (k: string) => string;
}

type TranslationStatus = "translated" | "pending" | "unavailable";
interface NewsArticle {
  id?: string;
  title: string;
  description?: string;
  url: string;
  image_url?: string;
  published_at?: string;
  original_title?: string;
  original_description?: string;
  translation_status?: TranslationStatus;
  tickers?: string[];
  tone?: "bullish" | "bearish";
  subject?: string;
}

const TICKER = /^[A-Z]{1,5}(?:-[A-Z]{1,2})?$/;

// Tickers first, then the subject as a guard for older cached payloads that lack it in tickers; "market" has no chart.
function symbolsOf(article: NewsArticle, max = 4) {
  return [...new Set([...(article.tickers ?? []), article.subject])].filter((symbol): symbol is string => !!symbol && symbol !== "market").slice(0, max);
}

function SymbolLinks({ symbols }: { symbols: string[] }) {
  return symbols.map((symbol) => (
    <Link key={symbol} className="news-ticker" to={`/desk?symbol=${encodeURIComponent(symbol)}`} aria-label={ui(`查看 ${symbol} 图表`, `View ${symbol} chart`)}>#{symbol}</Link>
  ));
}

// Neutral or unjudged articles carry no tag. A symbol subject links to its desk chart.
function ToneTag({ article }: { article: NewsArticle }) {
  if (!article.tone || !article.subject) return null;
  const bullish = article.tone === "bullish";
  const className = `news-tone ${bullish ? "is-up" : "is-dn"}`;
  const label = bullish ? ui("利好", "Bullish") : ui("利空", "Bearish");
  if (article.subject === "market") return <span className={className}>{label} {ui("大盘", "Market")}</span>;
  const { subject } = article;
  return (
    <Link className={className} to={`/desk?symbol=${encodeURIComponent(subject)}`} aria-label={ui(`查看 ${subject} 图表`, `View ${subject} chart`)}>
      {label} {subject}
    </Link>
  );
}

type NewsResult = Awaited<ReturnType<typeof fetchNews>>;

const CACHE_MS = 5 * 60 * 1000;
// The 「新」 marker fades out over its last seconds, then the next tick drops it.
const FRESH_MS = 60 * 1000;
const NEAR_TOP = 8;

// A reader counts as scrolled away when the list is scrolled inside its box, or, where the box does not scroll (phones),
// when the page has moved past its top.
function scrolledAway(feed: HTMLElement | null) {
  if (!feed) return false;
  if (feed.scrollHeight > feed.clientHeight + 1) return feed.scrollTop > NEAR_TOP;
  return feed.getBoundingClientRect().top < -NEAR_TOP;
}

function cleanArticles(input: unknown, lang: Lang): NewsArticle[] {
  return (Array.isArray(input) ? input : [])
    .map((article) => safeArticle(article, lang))
    .filter((article): article is NewsArticle => article !== null);
}

const translated = (article: NewsArticle) => article.translation_status === "translated";

// Added articles go on top, one row per URL; the list keeps its length (the server sends 12).
function mergeNews(added: NewsArticle[], list: NewsArticle[]) {
  const seen = new Set(added.map((article) => article.url));
  return [...added, ...list.filter((article) => !seen.has(article.url))].slice(0, Math.max(list.length, 12));
}
function articleImage(value?: string) {
  if (!value) return undefined;
  try {
    const url = new URL(value);
    if (url.protocol !== "https:" || url.username || url.password)
      return undefined;
    // Finnhub also returns publisher logos in this field, not article photos.
    if (
      /\/logo\//i.test(url.pathname) ||
      /(?:^|[\/_-])logo[^/]*\.(?:png|jpe?g|svg|webp)$/i.test(url.pathname)
    ) return undefined;
    return url.href;
  } catch {
    return undefined;
  }
}

function NewsImage({ src }: { src: string }) {
  const [failed, setFailed] = useState(false);
  if (failed) return null;
  return <img className="news-image" src={src} alt="" width={72} height={72} loading="lazy" decoding="async" referrerPolicy="no-referrer" onError={() => setFailed(true)} />;
}

function hasChinese(value?: string) {
  if (!value || /[<>]/.test(value)) return false;
  const han = value.match(/\p{Script=Han}/gu)?.length || 0;
  const latin = value.match(/[a-z]/gi)?.length || 0;
  return han >= 2 && han / Math.max(han + latin, 1) >= 0.25;
}
function safeArticle(article: NewsArticle, lang: Lang): NewsArticle | null {
  try {
    const url = new URL(article.url);
    if (
      !["http:", "https:"].includes(url.protocol) ||
      url.username ||
      url.password
    )
      return null;
    const english = lang === "en";
    const englishText = (value?: string) => value?.trim() && !hasChinese(value) ? value.trim() : "";
    // Pending and unavailable payloads use title for status copy. Legacy payloads can still carry a readable original.
    const wireHasCopy = article.translation_status !== "pending" && article.translation_status !== "unavailable";
    const titleEn = (wireHasCopy && englishText(article.title)) || englishText(article.original_title);
    const descriptionEn = (wireHasCopy && englishText(article.description)) || englishText(article.original_description);
    const translated = english ? Boolean(titleEn) :
      article.translation_status === "translated" &&
      hasChinese(article.title) &&
      (!article.description || hasChinese(article.description));
    const judged =
      (article.tone === "bullish" || article.tone === "bearish") &&
      (article.subject === "market" || (typeof article.subject === "string" && TICKER.test(article.subject)));
    return {
      ...article,
      url: url.href,
      image_url: articleImage(article.image_url),
      // The server already checks symbols against the SEC directory; this guards the browser cache.
      tickers: Array.isArray(article.tickers)
        ? article.tickers.filter((symbol) => typeof symbol === "string" && TICKER.test(symbol)).slice(0, 4)
        : [],
      tone: judged ? article.tone : undefined,
      subject: judged ? article.subject : undefined,
      original_title: article.original_title || article.title,
      original_description: article.original_description || article.description,
      title: translated
        ? (english ? titleEn : article.title)
        : article.title,
      description: translated ? (english ? descriptionEn : article.description) : "",
      translation_status: translated
        ? "translated"
        : article.translation_status === "pending"
          ? "pending"
          : "unavailable",
    };
  } catch {
    return null;
  }
}

export function NewsFlash(props: NewsFlashProps) {
  const lang = getLang();
  const previous = useRef(lang);
  const languageChanged = previous.current !== lang;
  useEffect(() => { previous.current = lang; }, [lang]);
  return <NewsFeed key={lang} {...props} lang={lang} languageChanged={languageChanged} />;
}

function NewsFeed({ t, lang, languageChanged }: NewsFlashProps & { lang: Lang; languageChanged: boolean }) {
  const revalidateOnMount = useRef(languageChanged);
  const zh = lang === "zh";
  const cache = zh ? KEYS.newsCache : KEYS.newsCacheEn;
  const [news, setNews] = useState<NewsArticle[]>([]);
  const [newsLoading, setNewsLoading] = useState(false);
  const [newsError, setNewsError] = useState("");
  const [translationMessage, setTranslationMessage] = useState("");
  const [translationStatus, setTranslationStatus] =
    useState<TranslationStatus>("translated");
  const [stale, setStale] = useState(false);
  const [fetchedAt, setFetchedAt] = useState("");
  const mounted = useRef(false);
  const generation = useRef(0);
  const controller = useRef<AbortController | null>(null);
  const retry = useRef<number | null>(null);
  const listRef = useRef<NewsArticle[]>([]);
  const queuedRef = useRef<NewsArticle[]>([]);
  const feedRef = useRef<HTMLDivElement>(null);
  const live = useRef(false);
  const [streaming, setStreaming] = useState(false);
  const [fresh, setFresh] = useState<Record<string, number>>({});
  const [queued, setQueued] = useState<NewsArticle[]>([]);
  const [, setTick] = useState(0);

  const show = useCallback((articles: NewsArticle[], added: NewsArticle[]) => {
    listRef.current = articles;
    setNews(articles);
    if (added.length) {
      const at = Date.now();
      setFresh((current) => ({ ...current, ...Object.fromEntries(added.map((article) => [article.url, at])) }));
    }
    if (articles.length && articles.every((article) => article.translation_status === "translated"))
      // News remains usable when browser storage is unavailable.
      writeJSON(cache, { savedAt: Date.now(), articles });
  }, [cache]);

  const applySnapshot = useCallback((result: NewsResult) => {
    const articles = cleanArticles(result.articles, lang);
    const pending = result.translationStatus === "pending" &&
      (zh || articles.some((article) => article.translation_status === "pending"));
    const status =
      pending
        ? "pending"
        : articles.some(
              (article) => article.translation_status === "unavailable",
            )
          ? "unavailable"
          : zh ? result.translationStatus || "unavailable" : "translated";
    // An article counts as new on the first snapshot that shows it translated; an empty list (first load) marks
    // nothing, while a list restored from the 5-minute cache marks what arrived since.
    const first = !listRef.current.length;
    const shown = new Set(listRef.current.filter(translated).map((article) => article.url));
    const added = first ? [] : articles.filter((article) => translated(article) && !shown.has(article.url));
    if (added.length && scrolledAway(feedRef.current)) {
      // Same rule as a news event: a scrolled reader gets the pill, not rows inserted above them.
      const held = new Set(added.map((article) => article.url));
      queuedRef.current = mergeNews(added, queuedRef.current);
      setQueued(queuedRef.current);
      show(articles.filter((article) => !held.has(article.url)), []);
    } else {
      queuedRef.current = [];
      setQueued([]);
      show(articles, added);
    }
    setTranslationStatus(status);
    setTranslationMessage(
      typeof result.translationMessage === "string" &&
        hasChinese(result.translationMessage)
        ? neutralLabel(result.translationMessage.slice(0, 200), "")
        : "",
    );
    setStale(!!result.stale);
    setFetchedAt(typeof result.fetchedAt === "string" ? result.fetchedAt : "");
  }, [show, zh, lang]);

  // `news` events carry the added articles and `stale`; `status` events carry only `stale`.
  const applyAdded = useCallback((data: Partial<NewsResult>) => {
    if (typeof data.stale === "boolean") setStale(data.stale);
    const shown = new Set([...listRef.current, ...queuedRef.current].map((article) => article.url));
    const added = cleanArticles(data.articles, lang).filter((article) => !shown.has(article.url));
    if (!added.length) return;
    // A reader scrolled into the list keeps their place; the pill brings the new rows in. Untranslated rows go
    // straight into the collapsed other-sources list, which never shifts the feed.
    const ready = added.filter(translated);
    let now = added;
    if (ready.length && scrolledAway(feedRef.current)) {
      queuedRef.current = mergeNews(ready, queuedRef.current);
      setQueued(queuedRef.current);
      now = added.filter((article) => !translated(article));
    }
    if (now.length) show(mergeNews(now, listRef.current), now.filter(translated));
  }, [show, lang]);

  const showQueued = useCallback(() => {
    const added = queuedRef.current;
    queuedRef.current = [];
    setQueued([]);
    if (added.length) show(mergeNews(added, listRef.current), added);
  }, [show]);

  const loadNews = useCallback(
    async (attempt = 0): Promise<void> => {
      if (retry.current !== null) window.clearTimeout(retry.current);
      retry.current = null;
      controller.current?.abort();
      const request = new AbortController();
      controller.current = request;
      const current = ++generation.current;
      setNewsLoading(true);
      setNewsError("");
      try {
        const result = await fetchNews(request.signal);
        if (!mounted.current || current !== generation.current) return;
        applySnapshot(result);
      } catch (failure) {
        if (mounted.current && current === generation.current && !request.signal.aborted) {
          // A snapshot still being prepared gets one scheduled retry; after it the feed is simply empty.
          const preparing = failure instanceof SnapshotPendingError;
          const retrying = preparing && attempt === 0;
          setNewsError(retrying ? "retrying" : preparing ? "unavailable" : "load_failed");
          if (retrying)
            retry.current = window.setTimeout(() => { retry.current = null; void loadNews(1); }, failure.retryAfterSeconds * 1000);
        }
      } finally {
        if (mounted.current && current === generation.current)
          setNewsLoading(false);
      }
    },
    [applySnapshot],
  );

  useEffect(() => {
    mounted.current = true;
    let cached = false;
    try {
      const value = JSON.parse(readRaw(cache) || "null");
      if (
        value &&
        Number.isFinite(value.savedAt) &&
        Date.now() - value.savedAt >= 0 &&
        Date.now() - value.savedAt < CACHE_MS &&
        Array.isArray(value.articles)
      ) {
        const articles = value.articles
          .map((article: NewsArticle) => safeArticle(article, lang))
          .filter(
            (article: NewsArticle | null): article is NewsArticle =>
              article !== null,
          );
        if (
          articles.length &&
          articles.every(
            (article: NewsArticle) =>
              article.translation_status === "translated",
          )
        ) {
          listRef.current = articles;
          setNews(articles);
          cached = true;
        }
      }
    } catch {
      /* Ignore corrupt or older-language cache entries. */
    }
    if (!cached || revalidateOnMount.current) void loadNews();
    return () => {
      mounted.current = false;
      generation.current += 1;
      controller.current?.abort();
      if (retry.current !== null) window.clearTimeout(retry.current);
    };
  }, [loadNews, cache, lang]);
  // The 5-minute poll only runs while the stream is down.
  useVisibleInterval(() => { if (retry.current === null && !live.current) void loadNews(); }, CACHE_MS);
  // Relative times tick, and expired 「新」 markers drop.
  useVisibleInterval(() => {
    setTick((tick) => tick + 1);
    setFresh((current) => {
      const kept = Object.entries(current).filter(([, at]) => Date.now() - at < FRESH_MS);
      return kept.length === Object.keys(current).length ? current : Object.fromEntries(kept);
    });
  }, 30 * 1000);

  // The stream is open only while the tab is visible; it reconnects with LIVE_BACKOFF and, once that is spent,
  // leaves the 5-minute poll in charge until the tab is shown again.
  useEffect(() => {
    let active = true;
    let source: EventSource | null = null;
    let timer: number | null = null;
    let failures = 0;
    const stop = () => {
      source?.close();
      source = null;
      live.current = false;
      setStreaming(false);
      if (timer !== null) window.clearTimeout(timer);
      timer = null;
    };
    const connect = () => {
      if (!active || document.hidden || source) return;
      let next: EventSource;
      try {
        next = new EventSource(apiURL(`/api/news/stream?${new URLSearchParams({ lang })}`));
      } catch {
        return;
      }
      source = next;
      next.addEventListener("snapshot", (event) => {
        if (source !== next) return;
        try {
          const result = JSON.parse((event as MessageEvent).data) as NewsResult;
          failures = 0;
          live.current = true;
          setStreaming(true);
          // The stream is newer than any request still in flight.
          generation.current += 1;
          controller.current?.abort();
          if (retry.current !== null) window.clearTimeout(retry.current);
          retry.current = null;
          applySnapshot(result);
          setNewsError("");
          setNewsLoading(false);
        } catch { /* Ignore malformed stream frames. */ }
      });
      for (const name of ["news", "status"])
        next.addEventListener(name, (event) => {
          if (source !== next) return;
          try {
            applyAdded(JSON.parse((event as MessageEvent).data) as Partial<NewsResult>);
          } catch { /* Ignore malformed stream frames. */ }
        });
      next.onerror = () => {
        if (source !== next) return;
        stop();
        const delay = LIVE_BACKOFF[failures++];
        // ±20% jitter so tabs dropped by the same restart do not reconnect in lockstep.
        if (delay !== undefined && active && !document.hidden)
          timer = window.setTimeout(() => { timer = null; connect(); }, delay * (0.8 + Math.random() * 0.4));
      };
    };
    const visibility = () => {
      if (document.hidden) stop();
      else if (!source && timer === null) {
        failures = 0;
        connect();
      }
    };
    connect();
    document.addEventListener("visibilitychange", visibility);
    return () => {
      active = false;
      stop();
      document.removeEventListener("visibilitychange", visibility);
    };
  }, [applySnapshot, applyAdded, lang]);

  // HH:MM on the New York clock, the market's clock.
  const clock = (value?: string) => {
    if (!value || !Number.isFinite(Date.parse(value))) return "";
    return new Intl.DateTimeFormat("en-GB", { timeZone: "America/New_York", hour: "2-digit", minute: "2-digit", hour12: false }).format(new Date(value));
  };
  const formatTime = (value?: string) => {
    if (!value || !Number.isFinite(Date.parse(value))) return "";
    const minutes = Math.max(
      0,
      Math.floor((Date.now() - Date.parse(value)) / 60000),
    );
    if (minutes < 1) return ui("刚刚", "Just now");
    if (minutes < 60) return ui(`${minutes} 分钟前`, `${minutes} min ago`);
    if (minutes < 1440)
      return ui(`${Math.floor(minutes / 60)} 小时前`, `${Math.floor(minutes / 60)} hr ago`);
    return new Date(value).toLocaleDateString(zh ? "zh-CN" : "en-US");
  };

  const translatedNews = news.filter(
    (article) => article.translation_status === "translated",
  );
  const untranslatedNews = news.filter(
    (article) => article.translation_status !== "translated",
  );
  const failureMessage = (zh && translationMessage) || ui("翻译暂不可用", "Translation unavailable");
  const failedCount = untranslatedNews.filter((article) => article.translation_status === "unavailable").length;
  const updateLabel = ui(`${untranslatedNews.length} 条未翻译`, `${untranslatedNews.length} not translated`);
  const loadingText = ui("正在加载市场新闻…", "Loading market news…");
  const loadingFeed = newsError === "retrying" || (newsLoading && !news.length);
  const emptyText = newsError === "load_failed"
    ? ui("新闻加载失败，请稍后重试。", "News could not be loaded. Please retry later.")
    : loadingFeed
      ? loadingText
      : !news.length
        ? ui("暂无新闻", "No news")
        : "";
  const newest = news.reduce((latest, article) => article.published_at && article.published_at > latest ? article.published_at : latest, "");
  const asOf = stale ? clock(fetchedAt || newest) : "";

  return (
    <div className="news-flash" role="region" aria-label={ui("新闻速递", "News flash")}>
    <Section title={t("newsTitle")} as="div" variant="region" actions={asOf ? <span className="news-live news-as-of">{ui(`截至 ${asOf}`, `As of ${asOf}`)}<span>ET</span></span> : streaming && !stale ? <span className="news-live"><span>{ui("实时", "Live")}</span><span>ET</span></span> : undefined}>
      {/* The count opens the untranslated list below, which only the Chinese interface has. */}
      {zh && translatedNews.length > 0 && translationStatus === "unavailable" && failedCount > 0 && (
        <details className="news-status">
          <summary>
            <Info size={13} aria-hidden="true" />
            <span>{updateLabel}</span>
            <ChevronDown size={12} aria-hidden="true" />
          </summary>
          <p role="status">{failureMessage}</p>
        </details>
      )}
      {!translatedNews.length && translationStatus === "pending" && (
        <p className="news-translation-note" role="status">
          {loadingText}
        </p>
      )}
      {!translatedNews.length && translationStatus === "unavailable" && (
        <p className="news-translation-note is-error" role="status">
          {failureMessage}
        </p>
      )}
      <div className="news-feed" aria-busy={newsLoading} ref={feedRef} onScroll={(event) => {
        if (event.currentTarget.scrollTop <= NEAR_TOP && queuedRef.current.length) showQueued();
      }}>
        <div className="news-new-pill-slot" aria-live="polite">
          {queued.length > 0 && (
            <button type="button" className="news-new-pill" onClick={() => {
              // The pill unmounts with the queue, so focus moves to the first new article instead of the body.
              flushSync(showQueued);
              feedRef.current?.querySelector<HTMLElement>(".news-item")?.focus({ preventScroll: true });
              const behavior = window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth";
              if (feedRef.current && feedRef.current.scrollHeight > feedRef.current.clientHeight + 1) feedRef.current.scrollTo({ top: 0, behavior });
              else feedRef.current?.scrollIntoView({ block: "start", behavior });
            }}>
              {ui(`${queued.length} 条新快讯`, `${queued.length} new ${queued.length === 1 ? "story" : "stories"}`)}
            </button>
          )}
        </div>
        {emptyText && (
          <StateLine kind={newsError === "load_failed" ? "error" : loadingFeed ? "loading" : "empty"} action={(newsError === "load_failed" || newsError === "unavailable") && !newsLoading ? { label: ui("重试", "Retry"), onClick: () => void loadNews() } : undefined}>{emptyText}</StateLine>
        )}
        {translatedNews.map((article, index) => {
          const title = withoutAttribution(article.title).trim() || "—";
          const description = withoutAttribution(article.description ?? "").trim();
          const hasDescription = Boolean(description && description !== title);
          const age = formatTime(article.published_at);
          const headline = (
            <>
              <time className="news-clock" dateTime={article.published_at}>{clock(article.published_at)}</time>
              <div className="news-copy">
                <div className="news-title-row">
                  <h3><ToneTag article={article} />{title}</h3>
                  {hasDescription && <ChevronDown size={14} aria-hidden="true" />}
                </div>
                {(age || fresh[article.url] || !!symbolsOf(article).length) && <div className="news-meta">
                  {fresh[article.url] && <span className="news-new-mark">{ui("新", "New")}</span>}
                  {age}
                  <SymbolLinks symbols={symbolsOf(article)} />
                </div>}
              </div>
              {article.image_url && <NewsImage key={article.image_url} src={article.image_url} />}
            </>
          );
          return (
            <article className={`news-item${index === 0 ? " is-lead" : ""}${fresh[article.url] ? " is-new" : ""}`} key={article.id || `${article.url}-${index}`} tabIndex={-1}>
              {hasDescription ? (
                <details className="news-article">
                  <summary>{headline}</summary>
                  <div className="news-article-detail"><p className="news-description">{description}</p></div>
                </details>
              ) : (
                <div className="news-article"><div className="news-static">{headline}</div></div>
              )}
            </article>
          );
        })}
        {zh && untranslatedNews.length > 0 && (
          <details className="news-untranslated">
            <summary className="ui-disclosure">
              <span>{ui("未翻译新闻", "Untranslated news")}</span>
              <span className="ui-badge">{untranslatedNews.length}</span>
              <ChevronDown size={14} aria-hidden="true" />
            </summary>
            <div>
              {untranslatedNews.map((article) => (
                <article key={article.id || article.url}>
                  <div>
                    {article.published_at && (
                      <time dateTime={article.published_at}>
                        {formatTime(article.published_at)}
                      </time>
                    )}
                    <SymbolLinks symbols={symbolsOf(article)} />
                  </div>
                  <p className="news-original-title">
                    {withoutAttribution(article.original_title?.trim() || article.title).trim() || "—"}
                  </p>
                </article>
              ))}
            </div>
          </details>
        )}
      </div>
      <footer>
        <span>
          {ui(`${translatedNews.length} 条`, translatedNews.length === 1 ? "1 article" : `${translatedNews.length} articles`)}
        </span>
      </footer>
    </Section>
    </div>
  );
}
