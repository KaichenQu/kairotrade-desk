import { Fragment, useId, useMemo, useRef, useState, useEffect, type RefObject } from "react";
import { getLang, ui } from "../i18n";
import {
  parseAnalysisChart,
  extractTextPriceLevels,
  referenceLevelLabel,
  type TextPriceLevel,
} from "../lib/analysisChart";
import { lastBarClosed } from "../lib/priceAction";
import { researchMarkdownWithoutSources } from "../lib/researchMarkdown";
import { neutralLabel } from "../lib/vendorNeutral";
import "../styles/analysis-chart.css";

export default function AnalysisChart({
  chart,
  text = "",
}: {
  chart?: unknown;
  text?: string;
}) {
  const lang = getLang();
  const data = useMemo(() => parseAnalysisChart(chart), [chart]);
  const levels = useMemo(
    // A level's name is a label, so a provider name anywhere in it goes, as on every other label.
    () => (data ? [] : extractTextPriceLevels(researchMarkdownWithoutSources(text), lang).map(level => ({ ...level, label: neutralLabel(level.label, "—") }))),
    [data, text, lang],
  );
  const levelLabel = (level: NonNullable<typeof data>["levels"][number]) =>
    referenceLevelLabel(level.basis);
  const container = useRef<HTMLElement>(null);
  const [width, setWidth] = useState(680);
  const [selected, setSelected] = useState<number | null>(null);
  const clipId = useId().replace(/:/g, "");
  useEffect(() => {
    if (!container.current) return;
    const observer = new ResizeObserver((entries) =>
      setWidth(Math.max(240, entries[0].contentRect.width)),
    );
    observer.observe(container.current);
    return () => observer.disconnect();
  }, [!!data, levels.length > 0]);
  if (!data && !levels.length) return null;
  if (!data) return <PriceLevelMap levels={levels} width={width} containerRef={container} />;
  const height = 256,
    left = 12,
    right = width - 62,
    top = 18,
    bottom = height - 32;
  const number = (value: number) =>
    new Intl.NumberFormat(getLang() === "en" ? "en-US" : "zh-CN", {
      maximumFractionDigits: 4,
    }).format(value);
  const min = data
    ? Math.min(data.scale.minPrice, ...data.levels.map((level) => level.price))
    : Math.min(...levels.map((level) => level.low));
  const max = data
    ? Math.max(data.scale.maxPrice, ...data.levels.map((level) => level.price))
    : Math.max(...levels.map((level) => level.high));
  const padding = (max - min) * 0.08 || Math.max(Math.abs(max) * 0.005, 0.01);
  const y = (price: number) =>
    bottom -
    ((price - min + padding) / (max - min + padding * 2)) * (bottom - top);
  const start = data?.scale.startTime || 0,
    end = data?.scale.endTime || 0;
  const x = (time: number) =>
    start === end
      ? (left + right) / 2
      : left + ((time - start) / (end - start)) * (right - left);
  const candle =
    data?.bars[
      Math.min(selected ?? data.bars.length - 1, data.bars.length - 1)
    ];
  const date = (time: number) =>
    new Date(time * 1000).toLocaleString(
      getLang() === "en" ? "en-US" : "zh-CN",
      {
        timeZone: "America/New_York",
        month: "2-digit",
        day: "2-digit",
        ...(end - start < 172800
          ? { hour: "2-digit", minute: "2-digit", hour12: false }
          : {}),
      },
    );
  const spacing =
    data && data.bars.length > 1
      ? Math.min(
          ...data.bars
            .slice(1)
            .map((bar, index) => x(bar.t) - x(data.bars[index].t)),
        )
      : 12;
  const bodyWidth = Math.max(0.65, Math.min(8, spacing * 0.65));
  const selectAt = (clientX: number) => {
    if (!data || !container.current) return;
    const bounds = container.current
      .querySelector("svg")
      ?.getBoundingClientRect();
    if (!bounds) return;
    const point = ((clientX - bounds.left) / bounds.width) * width;
    let closest = 0;
    data.bars.forEach((bar, index) => {
      if (
        Math.abs(x(bar.t) - point) < Math.abs(x(data.bars[closest].t) - point)
      )
        closest = index;
    });
    setSelected(closest);
  };
  return (
    <figure
      className="analysis-chart"
      ref={container}
      aria-label={
        data
          ? ui("价格结构图", "Price structure chart")
          : ui("文中价位图", "Price levels from text")
      }
    >
      <figcaption className="ac-heading">
        <strong>
          {data
            ? data.symbol || data.interval
              ? [data.symbol, data.interval].filter(Boolean).map((part, index) => <span key={index}>{part}</span>)
              : ui("价格结构", "Price structure")
            : ui("文中价位", "Price levels from text")}
        </strong>
      </figcaption>
      {candle && (
        <output className="ac-readout" aria-live="off">
          {/* The spaces between the spans keep copied text and screen readers separated; the flex gap spaces them visually. */}
          <span>{date(candle.t)} ET</span>{" "}
          <span className="ac-ohlc">
            {([["O", candle.open], ["H", candle.high], ["L", candle.low], ["C", candle.close]] as const).map(([label, value], index) => (
              <Fragment key={label}>{index > 0 && " "}<span><span className="ac-ohlc-label">{label}</span> {number(value)}</span></Fragment>
            ))}
          </span>
        </output>
      )}
      <svg
        viewBox={`0 0 ${width} ${height}`}
        role="img"
        aria-label={
          data
            ? ui(
                "真实时间与线性价格比例，左右键查看K线",
                "True time and linear price scale; arrow keys inspect candles",
              )
            : ui(
                "关键价位",
                "Key levels",
              )
        }
        tabIndex={data ? 0 : undefined}
        onPointerMove={(event) => selectAt(event.clientX)}
        onPointerLeave={() => setSelected(null)}
        onKeyDown={(event) => {
          if (
            !data ||
            !["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)
          )
            return;
          event.preventDefault();
          setSelected((index) =>
            event.key === "Home"
              ? 0
              : event.key === "End"
                ? data.bars.length - 1
                : Math.max(
                    0,
                    Math.min(
                      data.bars.length - 1,
                      (index ?? data.bars.length - 1) +
                        (event.key === "ArrowLeft" ? -1 : 1),
                    ),
                  ),
          );
        }}
      >
        <defs>
          <clipPath id={clipId}>
            <rect
              x={left - 5}
              y={top - 5}
              width={right - left + 10}
              height={bottom - top + 10}
            />
          </clipPath>
        </defs>
        {[0, 1, 2, 3].map((index) => {
          const price = min + ((max - min || padding) * index) / 3;
          return (
            <g key={index} className="ac-grid">
              <line x1={left} x2={right} y1={y(price)} y2={y(price)} />
              <text x={right + 8} y={y(price) + 4}>
                {number(price)}
              </text>
            </g>
          );
        })}
        <g clipPath={`url(#${clipId})`}>
          {data?.levels.map((level) => (
            <line
              key={level.id}
              className="ac-reference"
              x1={left}
              x2={right}
              y1={y(level.price)}
              y2={y(level.price)}
            >
              <title>
                {levelLabel(level)}: {number(level.price)}
              </title>
            </line>
          ))}
          {data?.bars.map((bar) => (
            <g
              key={bar.t}
              className={`ac-candle ${bar.close > bar.open ? "ac-up" : bar.close < bar.open ? "ac-down" : "ac-flat"}`}
              data-time={bar.t}
              data-open={bar.open}
              data-high={bar.high}
              data-low={bar.low}
              data-close={bar.close}
            >
              <title>
                {`${date(bar.t)} ET${ui("，", ", ")}O ${bar.open} H ${bar.high} L ${bar.low} C ${bar.close}`}
              </title>
              <line
                x1={x(bar.t)}
                x2={x(bar.t)}
                y1={y(bar.high)}
                y2={y(bar.low)}
              />
              <rect
                x={x(bar.t) - bodyWidth / 2}
                y={Math.min(y(bar.open), y(bar.close))}
                width={bodyWidth}
                height={Math.max(0.7, Math.abs(y(bar.open) - y(bar.close)))}
              />
            </g>
          ))}
          {levels.map((level, index) => (
            <g className="ac-text-level" key={`${level.label}-${index}`}>
              <title>
                {level.label}: {number(level.low)}
                {level.high !== level.low ? `–${number(level.high)}` : ""}
              </title>
              {level.high !== level.low && (
                <rect
                  x={left}
                  width={right - left}
                  y={y(level.high)}
                  height={y(level.low) - y(level.high)}
                />
              )}
              <line x1={left} x2={right} y1={y(level.low)} y2={y(level.low)} />
              {level.high !== level.low && (
                <line
                  x1={left}
                  x2={right}
                  y1={y(level.high)}
                  y2={y(level.high)}
                />
              )}
            </g>
          ))}
          {data && selected !== null && candle && (
            <line
              className="ac-crosshair"
              x1={x(candle.t)}
              x2={x(candle.t)}
              y1={top}
              y2={bottom}
            />
          )}
        </g>
        {data &&
          [
            start,
            ...(end - start > 0 && width > 440 ? [(start + end) / 2] : []),
            ...(end !== start ? [end] : []),
          ].map((time, index, items) => (
            <text
              className="ac-time"
              key={time}
              x={x(time)}
              y={height - 7}
              textAnchor={
                index === 0 && items.length > 1
                  ? "start"
                  : index === items.length - 1 && items.length > 1
                    ? "end"
                    : "middle"
              }
            >
              {date(time)}
            </text>
          ))}
      </svg>
      <div className="ac-meta">
        {data ? (
          <>
            <span className="ac-source">
              <span>{ui("价格数据", "Price data")}</span>
              {data.provenance.delayed === true && <span>{ui("延迟", "Delayed")}</span>}
            </span>
            {data.provenance.asOf && (
              <time dateTime={data.provenance.asOf}>
                {new Date(data.provenance.asOf)
                  .toISOString()
                  .replace("T", " ")
                  .slice(0, 16)}{" "}
                UTC
              </time>
            )}
            {data.provisional && !lastBarClosed(data.bars, data.interval) && (
              <span>{ui("末根收盘未确认", "Last close unconfirmed")}</span>
            )}
          </>
        ) : null}
      </div>
      {data?.levels.length || levels.length > 0 ? (
        <div className="ac-levels">
          {data
            ? data.levels.map((level) => (
                <span key={level.id}>
                  {levelLabel(level)} <b>{number(level.price)}</b>
                </span>
              ))
            : levels.map((level, index) => (
                <span key={index}>
                  {level.label}{" "}
                  <b>
                    {number(level.low)}
                    {level.low !== level.high ? `–${number(level.high)}` : ""}
                  </b>
                </span>
              ))}
        </div>
      ) : null}
      {data && (
        <details className="ac-data">
          <summary>{ui("OHLC 数据", "OHLC data")}</summary>
          <div className="ac-table-wrap" tabIndex={0}>
            <table>
              <thead>
                <tr>
                  <th>{ui("时间 ET", "Time ET")}</th>
                  {["O", "H", "L", "C"].map((key) => (
                    <th key={key}>{key}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {data.bars.map((bar) => (
                  <tr key={bar.t}>
                    <th>{date(bar.t)}</th>
                    <td>{number(bar.open)}</td>
                    <td>{number(bar.high)}</td>
                    <td>{number(bar.low)}</td>
                    <td>{number(bar.close)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </details>
      )}
    </figure>
  );
}

function PriceLevelMap({ levels, width, containerRef }: {
  levels: TextPriceLevel[];
  width: number;
  containerRef: RefObject<HTMLElement>;
}) {
  const height = Math.max(252, levels.length * 48 + 48);
  const top = 26, bottom = height - 26;
  const low = Math.min(...levels.map(level => level.low));
  const high = Math.max(...levels.map(level => level.high));
  const range = high - low || Math.max(high * 0.02, 1);
  const y = (price: number) => top + (high - price) / range * (bottom - top);
  const plotLeft = 24, plotRight = Math.max(76, width * 0.36);
  const labelX = Math.max(112, width * 0.51);
  const number = (price: number) => new Intl.NumberFormat(getLang() === "en" ? "en-US" : "zh-CN", { maximumFractionDigits: 4 }).format(price);
  const sorted = [...levels].sort((a, b) => (b.low + b.high) - (a.low + a.high));
  const labelYs = sorted.map(level => y((level.low + level.high) / 2));
  for (let i = 0; i < labelYs.length; i++) labelYs[i] = Math.max(top, labelYs[i], i ? labelYs[i - 1] + 44 : top);
  for (let i = labelYs.length - 1; i >= 0; i--) labelYs[i] = Math.min(bottom - 8, labelYs[i], i < labelYs.length - 1 ? labelYs[i + 1] - 44 : bottom - 8);
  return <figure className="analysis-chart ac-price-map" ref={containerRef} aria-label={ui("文中价位图", "Price levels from text")}>
    <figcaption className="ac-heading"><strong>{ui("关键价位", "Key levels")}</strong></figcaption>
    <svg viewBox={`0 0 ${width} ${height}`} style={{ height }} role="img" aria-label={ui("按真实价差排列的关键价位", "Key levels on a linear price scale")}>
      <line className="ac-price-spine" x1={plotLeft} x2={plotLeft} y1={top} y2={bottom} />
      {sorted.map((level, index) => {
        const centerY = y((level.low + level.high) / 2), labelY = labelYs[index];
        const kind = /阻力|高点|resistance|high/i.test(level.label) ? "resistance" : /支撑|低点|support|low/i.test(level.label) ? "support" : "pivot";
        const label = level.label.replace(/短期|中期|强/g, "").split("/")[0];
        return <g key={`${level.label}-${index}`} className={`ac-text-level ac-zone-${kind}`} data-low={level.low} data-high={level.high}>
          <title>{level.label}: {number(level.low)}{level.high !== level.low ? `–${number(level.high)}` : ""}</title>
          {level.high !== level.low && <rect x={plotLeft} width={plotRight - plotLeft} y={y(level.high)} height={Math.max(1, y(level.low) - y(level.high))} rx="3" />}
          <line x1={plotLeft} x2={plotRight} y1={y(level.low)} y2={y(level.low)} />
          {level.high !== level.low && <line x1={plotLeft} x2={plotRight} y1={y(level.high)} y2={y(level.high)} />}
          <path className="ac-level-leader" d={`M${plotRight + 5},${centerY} L${plotRight + 16},${centerY} L${labelX - 12},${labelY} L${labelX - 5},${labelY}`} />
          <circle cx={plotLeft} cy={centerY} r="2.5" />
          <text className="ac-zone-price" x={labelX} y={labelY - 2}>{number(level.low)}{level.high !== level.low ? `–${number(level.high)}` : ""}</text>
          <text className="ac-zone-name" x={labelX} y={labelY + 15}>{label}</text>
        </g>;
      })}
    </svg>
  </figure>;
}
