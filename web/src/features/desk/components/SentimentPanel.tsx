import { useEffect, useId, useRef, useState } from "react";
import { fetchSentiment, type SentimentDigest, type SentimentPost, type SentimentTone } from "../../../lib/api";
import { useAccountAccess } from "../../../lib/accountAccess";
import { futuresContract } from "../../../lib/futuresContracts";
import { fmtClock, ptParts } from "../../../lib/helpers";
import { neutralLabel, withoutAttribution } from "../../../lib/vendorNeutral";
import { getLang, ui } from "../../../i18n";

const BIAS = {
  bullish: () => ui("多", "Bullish"),
  bearish: () => ui("空", "Bearish"),
  neutral: () => ui("中性", "Neutral"),
  mixed: () => ui("分歧", "Mixed"),
} as const;

const SHOWN = 5;

// Color carries the tone on screen; screen readers get the word.
function ToneLabel({ tone }: { tone?: SentimentTone }) {
  if (tone !== "bullish" && tone !== "bearish") return null;
  return <span className="ui-visually-hidden">{tone === "bullish" ? ui("利多", "Bullish") : ui("利空", "Bearish")} </span>;
}

// Continuous futures (`CL1!`, `NYMEX:CL1!`) compare by contract root, anything else by the upper-cased ticker;
// a trailing `=F` (`ES=F`) is dropped first so it meets `ES` and `ES1!`.
const root = (symbol: string) => {
  const bare = symbol.trim().replace(/=F$/i, "");
  return futuresContract(bare)?.root ?? bare.toUpperCase().replace(/^(?:US|NASDAQ|NYSE|AMEX|CBOE):/, "");
};

export function sentimentFor(digest: SentimentDigest | null, symbol: string) {
  return digest?.items.find((item) => root(item.symbol) === root(symbol)) ?? null;
}

// Missing snapshots and failed reads keep the existing empty state.
export function loadSentiment(signal?: AbortSignal, symbol?: string): Promise<SentimentDigest | null> {
  return fetchSentiment(signal, symbol).catch(() => null);
}

// Views when the post has them, else likes plus reposts; a post with no counts has no score.
const traction = (post: SentimentPost) =>
  post.views ?? (post.likes == null && post.reposts == null ? undefined : (post.likes ?? 0) + (post.reposts ?? 0));

// Highest traction first; posts without counts keep their original order at the end (sort is stable).
export function byTraction(posts: SentimentPost[]) {
  return [...posts].sort((a, b) => (traction(b) ?? -1) - (traction(a) ?? -1));
}

// 万/亿 in Chinese, k/M in English.
export const compactCount = (value: number) =>
  new Intl.NumberFormat(ui("zh-CN", "en-US"), { notation: "compact", maximumFractionDigits: 1 }).format(value).replace("K", "k");

export function postAge(at: string | undefined, now = Date.now()) {
  const time = Date.parse(at ?? "");
  if (!Number.isFinite(time)) return "";
  const minutes = Math.max(0, Math.floor((now - time) / 60000));
  if (minutes < 1) return ui("刚刚", "just now");
  if (minutes < 60) return ui(`${minutes} 分钟前`, `${minutes}m ago`);
  if (minutes < 1440) return ui(`${Math.floor(minutes / 60)} 小时前`, `${Math.floor(minutes / 60)}h ago`);
  return ui(`${Math.floor(minutes / 1440)} 天前`, `${Math.floor(minutes / 1440)}d ago`);
}

const ICONS = {
  likes: <path d="M8 13.5S2 10 2 6a3 3 0 0 1 6-1 3 3 0 0 1 6 1c0 4-6 7.5-6 7.5Z" />,
  reposts: <path d="M4 6V5a2 2 0 0 1 2-2h7m0 0-2-2m2 2-2 2M12 10v1a2 2 0 0 1-2 2H3m0 0 2 2m-2-2 2-2" />,
  views: <><path d="M1.5 8S4 3.5 8 3.5 14.5 8 14.5 8 12 12.5 8 12.5 1.5 8 1.5 8Z" /><circle cx="8" cy="8" r="2" /></>,
};

function Engagement({ post }: { post: SentimentPost }) {
  const labels = { likes: ui("点赞", "likes"), reposts: ui("转发", "reposts"), views: ui("浏览", "views") };
  const metrics = (["likes", "reposts", "views"] as const).filter((key) => post[key] != null);
  if (metrics.length === 0) return null;
  return (
    <span className="sentiment-engagement">
      {metrics.map((key) => (
        <span key={key} data-metric={key}>
          <svg viewBox="0 0 16 16" aria-hidden="true">{ICONS[key]}</svg>
          {compactCount(post[key]!)}
          <span className="ui-visually-hidden"> {labels[key]}</span>
        </span>
      ))}
    </span>
  );
}

// Bodies longer than about four dock lines clamp behind a toggle; shorter ones never clamp, so nothing hides without a way back.
const clampAt = (body: string, translated: boolean) => [...body].length > (translated ? 80 : 180);

function PostRow({ post }: { post: SentimentPost }) {
  const id = useId();
  const [original, setOriginal] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const zh = getLang() === "zh";
  const translated = zh && !!post.zh;
  const gist = post.gist && withoutAttribution(post.gist).trim();
  const text = withoutAttribution(post.text);
  const body = translated ? withoutAttribution(post.zh!) : text;
  // A gist stands in for the body, which then opens whole under 展开; without one the body clamps as before.
  const long = !!gist || clampAt(body, translated);
  const age = postAge(post.at);
  return (
    <li className="sentiment-post">
      <div className="sentiment-meta">
        <span className="sentiment-author">{neutralLabel(post.author, "—")}</span>
        {age && <time dateTime={post.at}>{age}</time>}
        <Engagement post={post} />
      </div>
      {gist && <p className="sentiment-gist" data-tone={post.tone}><ToneLabel tone={post.tone} />{gist}</p>}
      <p id={`${id}-body`} className="sentiment-body" hidden={gist ? !expanded : undefined} data-clamped={!gist && long && !expanded ? "" : undefined}>{body}</p>
      {original && <p id={`${id}-original`} className="sentiment-original">{text}</p>}
      {(translated || long) && (
        <div className="sentiment-actions">
          {long && (
            <button type="button" aria-expanded={expanded} aria-controls={`${id}-body`} onClick={() => setExpanded(!expanded)}>
              {expanded ? ui("收起", "Less") : ui("展开", "More")}
            </button>
          )}
          {translated && (
            <button type="button" aria-expanded={original} aria-controls={`${id}-original`} onClick={() => setOriginal(!original)}>
              {ui("原文", "Original")}
            </button>
          )}
        </div>
      )}
    </li>
  );
}

export function SentimentView({ digest, symbol }: { digest: SentimentDigest | null; symbol: string }) {
  const [all, setAll] = useState(false);
  const listId = useId();
  const item = sentimentFor(digest, symbol);
  if (!item) return null;
  const generated = new Date(digest?.generatedAt ?? "");
  const at = Number.isNaN(generated.getTime()) ? null : ptParts(generated);
  const posts = byTraction(item.posts.filter((post) => !post.offTopic));
  const rest = posts.length - SHOWN;
  return (
    <section className="sentiment" aria-labelledby="sentiment-title">
      <div className="ms-heading">
        <h2 id="sentiment-title">{ui("舆情", "Sentiment")}</h2>
        {at && <span>{at.dateStr.slice(5)} {fmtClock(at)} PT</span>}
      </div>
      <article className="ms-card">
        <div className="sentiment-lead">
          <span className="sentiment-bias" data-bias={item.bias}>{BIAS[item.bias]()}</span>
          {item.points?.length ? (
            <ul className="sentiment-points">
              {item.points.map((point, index) => <li key={index} data-tone={point.tone}><ToneLabel tone={point.tone} />{withoutAttribution(point.text)}</li>)}
            </ul>
          ) : item.summary && <p className="sentiment-summary">{withoutAttribution(item.summary)}</p>}
        </div>
        {item.themes.length > 0 && (
          <ul className="sentiment-themes">
            {item.themes.map((theme, index) => <li key={index}>{theme}</li>)}
          </ul>
        )}
        {posts.length > 0 && (
          <ul id={listId} className="sentiment-posts">
            {(all ? posts : posts.slice(0, SHOWN)).map((post, index) => <PostRow key={index} post={post} />)}
          </ul>
        )}
        {rest > 0 && (
          <button type="button" className="sentiment-more" aria-expanded={all} aria-controls={listId} onClick={() => setAll(!all)}>
            {all ? ui("收起", "Show less") : ui(`更多 ${rest} 条`, `${rest} more`)}
          </button>
        )}
      </article>
    </section>
  );
}

export const SENTIMENT_RETRY_MS = 60_000;
export const SENTIMENT_RETRIES = 10;

// A symbol without a digest joins the next shared scan: re-read every SENTIMENT_RETRY_MS, at most SENTIMENT_RETRIES
// times, and at once when the tab becomes visible again. `read` resolves true once the digest arrived. Returns stop.
export function retrySentiment(
  read: (signal: AbortSignal) => Promise<boolean>,
  page: Pick<Document, "hidden" | "addEventListener" | "removeEventListener"> = document,
) {
  let tries = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let inflight: AbortController | null = null;
  let stopped = false;
  const stop = () => {
    stopped = true;
    clearTimeout(timer);
    inflight?.abort();
    page.removeEventListener("visibilitychange", onVisible);
  };
  const attempt = () => {
    clearTimeout(timer);
    // A hidden tab waits for the visibility event instead of reading.
    if (stopped || inflight || tries >= SENTIMENT_RETRIES || page.hidden) return;
    tries++;
    const controller = (inflight = new AbortController());
    void read(controller.signal).then((arrived) => {
      if (controller.signal.aborted) return;
      inflight = null;
      if (arrived || tries >= SENTIMENT_RETRIES) stop();
      else timer = setTimeout(attempt, SENTIMENT_RETRY_MS);
    });
  };
  const onVisible = () => { if (!page.hidden) attempt(); };
  page.addEventListener("visibilitychange", onVisible);
  timer = setTimeout(attempt, SENTIMENT_RETRY_MS);
  return stop;
}

// Read each selected symbol once per mount and sign-in state, then keep re-reading while it has no digest and is `shown`.
export default function SentimentPanel({ symbol, shown = true }: { symbol: string; shown?: boolean }) {
  const { authenticated } = useAccountAccess();
  const key = `${authenticated}:${symbol}:${getLang()}`;
  const [loaded, setLoaded] = useState<{ key: string; digest: SentimentDigest | null } | null>(null);
  const current = loaded && loaded.key === key ? loaded : null;
  const missing = current !== null && !sentimentFor(current.digest, symbol);
  const pending = useRef<{ key: string; controller: AbortController; promise: Promise<SentimentDigest | null>; timer?: number } | null>(null);
  useEffect(() => {
    if (pending.current?.timer) window.clearTimeout(pending.current.timer);
    if (pending.current?.key !== key) {
      pending.current?.controller.abort();
      const controller = new AbortController();
      pending.current = { key, controller, promise: loadSentiment(controller.signal, symbol) };
    }
    const request = pending.current;
    let active = true;
    void request.promise.then((next) => {
      if (active && !request.controller.signal.aborted) setLoaded({ key, digest: next });
    });
    return () => {
      active = false;
      // Reuse the pending read when development effects replay synchronously.
      request.timer = window.setTimeout(() => request.controller.abort(), 0);
    };
  }, [key, symbol]);
  useEffect(() => {
    if (!missing || !shown) return;
    return retrySentiment(async (signal) => {
      const next = await loadSentiment(signal, symbol);
      if (signal.aborted || !sentimentFor(next, symbol)) return false;
      setLoaded({ key, digest: next });
      return true;
    });
  }, [missing, shown, key, symbol]);
  return <SentimentView key={symbol} digest={current?.digest ?? null} symbol={symbol} />;
}
