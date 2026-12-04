import { useMemo } from "react";
import { Info } from "lucide-react";
import { getLang, ui } from "../i18n";
import { buildMarketStructure } from "../lib/marketStructure";
import type { Bar } from "../lib/helpers";
import { lastBarClosed } from "../lib/priceAction";
import CotCard from "./CotCard";

function PowerLine({
  values,
  scale,
  label,
  tone,
}: {
  values: number[];
  scale: number;
  label: string;
  tone: "up" | "down";
}) {
  const width = 120,
    height = 36,
    middle = height / 2;
  const points = values
    .map(
      (value, index) =>
        `${values.length > 1 ? (index * (width - 4)) / (values.length - 1) + 2 : width / 2},${middle - (value / (scale || 1)) * (middle - 3)}`,
    )
    .join(" ");
  return (
    <svg
      className={`ms-power-line ms-${tone}`}
      viewBox={`0 0 ${width} ${height}`}
      role="img"
      aria-label={label}
    >
      <line
        x1="0"
        x2={width}
        y1={middle}
        y2={middle}
        className="ms-zero-line"
      />
      <polyline
        points={points}
        fill="none"
        stroke="currentColor"
        strokeWidth="1.4"
        strokeLinejoin="round"
        strokeLinecap="round"
      />
    </svg>
  );
}

export default function MarketStructurePanel({
  bars,
  interval,
  symbol,
  volumeComplete = true,
}: {
  bars: Bar[];
  interval: string;
  symbol?: string;
  volumeComplete?: boolean;
}) {
  const structure = useMemo(() => buildMarketStructure(bars), [bars]);
  const locale = getLang() === "en" ? "en-US" : "zh-CN";
  const number = (value: number | null, compact = false) =>
    value === null
      ? "—"
      : new Intl.NumberFormat(locale, {
          maximumFractionDigits: compact ? 1 : 4,
          ...(compact ? { notation: "compact" as const } : {}),
        }).format(value);
  const power = structure.elderRay;
  const powerScale = power
    ? Math.max(
        ...power.history.flatMap((point) => [
          Math.abs(point.bull),
          Math.abs(point.bear),
        ]),
        Math.abs(power.bullPower),
        Math.abs(power.bearPower),
      )
    : 0;
  const signed = (value: number | null) =>
    value === null ? "—" : `${value >= 0 ? "+" : ""}${number(value)}`;
  const tone = (value: number | null) =>
    value === null ? undefined : value >= 0 ? "ms-up" : "ms-down";
  const totalVolume =
    structure.volumeAvailable && volumeComplete
      ? (structure.upVolume || 0) +
        (structure.downVolume || 0) +
        (structure.neutralVolume || 0)
      : 0;
  const volumeKnown = totalVolume > 0;
  const emaDelta =
    structure.lastPrice !== null && structure.ema20
      ? ((structure.lastPrice - structure.ema20) / structure.ema20) * 100
      : null;
  return (
    <>
    <section
      className="market-structure"
      aria-labelledby="market-structure-title"
    >
      <div className="ms-heading">
        <h2 id="market-structure-title">
          {ui("市场结构", "Market structure")}
        </h2>
        {!structure.available && <span>{ui("数据不足", "Insufficient data")}</span>}
      </div>
      <article className="ms-card" data-metric="power">
        <div className="ms-card-heading">
          <h3>{ui("多空力度", "Bull / bear power")}</h3>
        </div>
        {structure.available && (
          <details className="ms-info">
            <summary
              aria-label={ui("K线计数", "Candle counts")}
            >
              <Info size={14} />
            </summary>
            <dl className="ms-candle-counts">
              <div><dt>{ui("阳柱", "Up")}</dt><dd>{structure.upBars}</dd></div>
              <div><dt>{ui("阴柱", "Down")}</dt><dd>{structure.downBars}</dd></div>
              <div><dt>{ui("平柱", "Flat")}</dt><dd>{structure.flatBars}</dd></div>
            </dl>
          </details>
        )}
        <div className="ms-power-row">
          <div>
            <span>{ui("多头", "Bull")}</span>
            <strong
              className={tone(power?.bullPower ?? null)}
              aria-label={
                power
                  ? `${ui("多头力度", "Bull power")} ${power.bullPower}`
                  : undefined
              }
            >
              {signed(power?.bullPower ?? null)}
            </strong>
          </div>
          {power && (
            <PowerLine
              values={power.history.map((point) => point.bull)}
              scale={powerScale}
              tone="up"
              label={ui(
                `最近 ${power.history.length} 根 K 线的多头力度，含正负值`,
                `Last ${power.history.length} signed bull power values`,
              )}
            />
          )}
        </div>
        <div className="ms-power-row">
          <div>
            <span>{ui("空头", "Bear")}</span>
            <strong
              className={tone(power?.bearPower ?? null)}
              aria-label={
                power
                  ? `${ui("空头力度", "Bear power")} ${power.bearPower}`
                  : undefined
              }
            >
              {signed(power?.bearPower ?? null)}
            </strong>
          </div>
          {power && (
            <PowerLine
              values={power.history.map((point) => point.bear)}
              scale={powerScale}
              tone="down"
              label={ui(
                `最近 ${power.history.length} 根 K 线的空头力度，含正负值`,
                `Last ${power.history.length} signed bear power values`,
              )}
            />
          )}
        </div>
      </article>
      <article className="ms-card" data-metric="volume">
        <div className="ms-card-heading">
          <h3>{ui("阴阳量","Candle volume")}</h3>
        </div>
        <div className="ms-pair">
          <div>
            <strong className="ms-up">
              {number(volumeKnown ? structure.upVolume : null, true)}
            </strong>
            <span>{ui("阳柱量", "Up-candle volume")}</span>
          </div>
          <div>
            <strong className="ms-down">
              {number(volumeKnown ? structure.downVolume : null, true)}
            </strong>
            <span>{ui("阴柱量", "Down-candle volume")}</span>
          </div>
        </div>
        {volumeKnown ? (
          <div
            className="ms-balance"
            role="img"
            aria-label={ui(
              `阳柱量 ${structure.upVolume}，阴柱量 ${structure.downVolume}，平柱量 ${structure.neutralVolume}`,
              `Up-candle volume ${structure.upVolume}, down ${structure.downVolume}, flat ${structure.neutralVolume}`,
            )}
          >
            <span
              className="ms-up-fill"
              style={{
                width: `${((structure.upVolume || 0) / totalVolume) * 100}%`,
              }}
            />
            <span
              className="ms-down-fill"
              style={{
                width: `${((structure.downVolume || 0) / totalVolume) * 100}%`,
              }}
            />
            <span
              className="ms-flat-fill"
              style={{
                width: `${((structure.neutralVolume || 0) / totalVolume) * 100}%`,
              }}
            />
          </div>
        ) : (
          <span className="ms-unavailable">
            {ui("暂无可验证成交量", "Volume unavailable")}
          </span>
        )}
      </article>
      <article className="ms-card" data-metric="range">
        <div className="ms-card-heading">
          <h3>{ui("区间位置", "Range position")}</h3>
        </div>
        <div className="ms-range-value">
          <strong>
            {structure.rangePositionPercent === null
              ? "—"
              : `${structure.rangePositionPercent.toFixed(0)}%`}
          </strong>
          <span>{ui("区间位置", "Range position")}</span>
        </div>
        <div
          className="ms-range-track"
          role="img"
          aria-label={ui(
            `区间下沿 ${number(structure.rangeLow)}，上沿 ${number(structure.rangeHigh)}`,
            `Range low ${number(structure.rangeLow)}, high ${number(structure.rangeHigh)}`,
          )}
        >
          {structure.rangePositionPercent !== null && (
            <span
              style={{
                left: `${Math.max(0, Math.min(100, structure.rangePositionPercent))}%`,
              }}
            />
          )}
        </div>
        <div className="ms-range-labels">
          <span>{number(structure.rangeLow)}</span>
          <span>{number(structure.rangeHigh)}</span>
        </div>
        <div className="ms-average">
          <span>EMA 20</span>
          <strong>{number(structure.ema20)}</strong>
          <span className={tone(emaDelta)}>
            {emaDelta === null
              ? "—"
              : `${emaDelta >= 0 ? "+" : ""}${emaDelta.toFixed(2)}%`}
          </span>
        </div>
      </article>
      {(structure.available ? !lastBarClosed(bars, interval) : structure.reason !== "insufficient_data") && (
        <span className="ms-window-note">
          {structure.available
            ? ui("末根收盘未确认","Last close unconfirmed")
            : ui("数据无法核对", "Current data cannot be verified")}
        </span>
      )}
    </section>
    {/* COT is its own inspector section after market structure, so closing 市场结构 leaves it open. */}
    <CotCard symbol={symbol || ""} />
    </>
  );
}
