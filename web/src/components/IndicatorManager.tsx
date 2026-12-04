import { useMemo, useState } from "react";
import { createPortal } from "react-dom";
import {
  Check,
  ChevronRight,
  Eye,
  EyeOff,
  Plus,
  Search,
  SlidersHorizontal,
  Trash2,
} from "lucide-react";
import { getLang, ui } from "../i18n";
import { Button } from "./ui/button";
import StateLine from "./ui/StateLine";
import type { Bar } from "../lib/helpers";
import {
  calculateIndicator,
  createIndicator,
  INDICATOR_CATALOG,
  type IndicatorConfig,
  type IndicatorKind,
} from "../lib/indicators";
import { lineLabel } from "../lib/indicatorLabels";
import { isSessionInterval, SESSION_LEVEL_KEYS, type OrMinutes, type SessionLevelKey, type SessionLevelsConfig } from "../lib/sessionLevels";
import { Select, SelectOption } from "./ui/Select";
import Dialog from "./ui/Dialog";
import { OverlayPresence } from "./ui/OverlayPresence";
import { Tabs } from "./ui/Tabs";
import "../styles/indicators.css";

interface Props {
  indicators: IndicatorConfig[];
  onChange: (next: IndicatorConfig[]) => void;
  bars?: Bar[];
  sessionLevels?: SessionLevelsConfig;
  onSessionLevelsChange?: (next: SessionLevelsConfig) => void;
  interval?: string;
}
type Tab = "library" | "settings" | "levels";
export const sessionLevelLabel = (key: SessionLevelKey | "vwap") => ({
  priorHigh: ui("前日高", "Prior high"),
  priorLow: ui("前日低", "Prior low"),
  priorClose: ui("前日收", "Prior close"),
  onHigh: ui("隔夜高", "ON high"),
  onLow: ui("隔夜低", "ON low"),
  orHigh: ui("开盘区间高", "OR high"),
  orLow: ui("开盘区间低", "OR low"),
  vwap: ui("VWAP（K 线推算）", "VWAP (bar-derived)"),
})[key];
const LIMIT = 12;
const SOURCES = [
  "open",
  "high",
  "low",
  "close",
  "hl2",
  "hlc3",
  "ohlc4",
] as const;
const INDICATOR_ERRORS: Record<string, () => string> = {
  UNSUPPORTED_INDICATOR: () => ui("不支持的指标", "Unsupported indicator"),
  INVALID_BARS: () => ui("行情数据无效", "The market data is invalid"),
  MACD_PERIODS: () => ui("快线周期须小于慢线周期", "The fast period must be shorter than the slow period"),
  FORMULA_EMPTY: () => ui("请输入公式", "Enter a formula"),
  FORMULA_TOO_LONG: () => ui("公式过长", "The formula is too long"),
  FORMULA_CHARS: () => ui("公式含无效字符，或内容过长", "The formula has invalid characters or is too long"),
  FORMULA_DEPTH: () => ui("公式嵌套过深", "The formula is nested too deeply"),
  PAREN_MISMATCH: () => ui("括号不匹配", "Parentheses do not match"),
  FORMULA_NUMBER: () => ui("公式数值无效", "The formula contains an invalid number"),
  FORMULA_NAME: () => ui("公式中有不支持的函数或变量", "The formula uses an unsupported name"),
  FUNC_PAREN: () => ui("函数缺少括号", "A function is missing its parentheses"),
  FUNC_ARGS: () => ui("函数参数数量错误", "A function has the wrong number of arguments"),
  PERIOD_RANGE: () => ui("周期须为 1 至 500 的整数", "The period must be an integer from 1 to 500"),
  FORMULA_FORMAT: () => ui("公式格式错误", "The formula is malformed"),
  FORMULA_OVERFLOW: () => ui("公式计算出现无效数值", "The formula produced an invalid number"),
};
function indicatorError(code: string) {
  return INDICATOR_ERRORS[code]?.() ?? ui("指标计算失败", "The indicator could not be calculated");
}
function indicatorName(config: IndicatorConfig) {
  const item = INDICATOR_CATALOG.find((entry) => entry.kind === config.kind);
  return (
    config.name ||
    item?.label() ||
    config.kind.toUpperCase()
  );
}

export default function IndicatorManager({
  indicators,
  onChange,
  bars = [],
  sessionLevels,
  onSessionLevelsChange,
  interval = "",
}: Props) {
  const [open, setOpen] = useState(false);
  const [tab, setTab] = useState<Tab>("library");
  const hasLevels = !!sessionLevels && !!onSessionLevelsChange;
  const levelsEnabled = isSessionInterval(interval);
  const [search, setSearch] = useState("");
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const selected =
    indicators.find((item) => item.id === selectedId) || indicators[0];
  const catalogItem = INDICATOR_CATALOG.find(
    (item) => item.kind === selected?.kind,
  );
  const lang = getLang();
  const preview = useMemo(() => {
    if (!selected) return null;
    try {
      return calculateIndicator(bars, selected);
    } catch {
      return {
        lines: [],
        pane: selected.pane || "overlay",
        error: ui("无法计算此指标", "Unable to calculate this indicator"),
      };
    }
  }, [bars, selected, lang]);
  // The Dialog returns focus to the trigger on close.
  const close = () => setOpen(false);
  function update(patch: Partial<IndicatorConfig>) {
    if (!selected) return;
    onChange(
      indicators.map((item) =>
        item.id === selected.id ? { ...item, ...patch } : item,
      ),
    );
  }
  function add(kind: IndicatorKind) {
    if (indicators.length >= LIMIT) return;
    const item = createIndicator(kind);
    onChange([...indicators, item]);
    setSelectedId(item.id);
    setTab("settings");
  }
  const filtered = INDICATOR_CATALOG.filter((item) =>
    `${item.label('zh')} ${item.label('en')} ${item.shortName}`
      .toLowerCase()
      .includes(search.trim().toLowerCase()),
  );

  return (
    <>
      <button
        type="button"
        className="indicator-manager-trigger"
        aria-haspopup="dialog"
        title={ui("指标", "Indicators")}
        onClick={() => setOpen(true)}
      >
        <SlidersHorizontal size={15} />
        <span>{ui("指标", "Indicators")}</span>
        {indicators.filter((item) => item.enabled).length > 0 && (
          <span className="im-trigger-count">
            {indicators.filter((item) => item.enabled).length}
          </span>
        )}
      </button>
      <OverlayPresence>{open && createPortal(
        <Dialog
          open
          onClose={close}
          title={ui("技术指标", "Technical indicators")}
          size="lg"
          className="indicator-dialog"
          footer={<>
            <span className="im-count">
              {indicators.length} / {LIMIT}
            </span>
            <Button type="button" onClick={close}>
              <Check size={15} />
              {ui("完成", "Done")}
            </Button>
          </>}
        >
            <div className="im-navigation">
              <Tabs
                label={ui("指标管理", "Indicator manager")}
                value={tab}
                onChange={(next) => setTab(next as Tab)}
                panel={(value) => `im-${value}`}
                items={[
                  { value: "library", label: ui("指标库", "Library") },
                  { value: "settings", label: <>{ui("已添加", "Added")}<span>{indicators.length}</span></> },
                  ...(hasLevels ? [{ value: "levels", label: ui("时段价位", "Session levels") }] : []),
                ]}
              />
            </div>
            {tab === "library" ? (
              <section
                id="im-library"
                role="tabpanel"
                aria-labelledby="im-library-tab"
                className="im-library"
              >
                <label className="im-search">
                  <Search size={16} />
                  <input
                    aria-label={ui("搜索指标", "Search indicators")}
                    placeholder={ui("搜索名称", "Search by name")}
                    value={search}
                    onChange={(event) => setSearch(event.target.value)}
                  />
                </label>
                <div className="im-catalog">
                  {filtered.map((item) => (
                    <button
                      type="button"
                      className="im-catalog-item"
                      key={item.kind}
                      disabled={indicators.length >= LIMIT}
                      aria-label={`${ui("添加", "Add")} ${item.label()}`}
                      onClick={() => add(item.kind)}
                    >
                      <span className="im-kind-symbol">{item.shortName}</span>
                      <span className="im-catalog-label">
                        <strong>
                          {item.label()}
                        </strong>
                        <small>
                          {item.kind === "custom"
                            ? ui("本地公式", "Local formula")
                            : item.pane === "overlay"
                              ? ui("主图", "Overlay")
                              : ui("副图", "Separate pane")}
                        </small>
                      </span>
                      <Plus size={17} />
                    </button>
                  ))}
                </div>
                {!filtered.length && (
                  <StateLine kind="empty">{ui("没有匹配的指标", "No matching indicators")}</StateLine>
                )}
                {indicators.length >= LIMIT && (
                  <p className="im-limit" role="status">
                    {ui("最多添加 12 个指标", "Up to 12 indicators")}
                  </p>
                )}
              </section>
            ) : tab === "levels" && sessionLevels && onSessionLevelsChange ? (
              <section
                id="im-levels"
                role="tabpanel"
                aria-labelledby="im-levels-tab"
                className="im-library im-levels"
              >
                <fieldset className="im-level-group" disabled={!levelsEnabled}>
                  <legend>{ui("时段价位", "Session levels")}</legend>
                  {!levelsEnabled && (
                    <p className="im-limit" role="status">
                      {ui("仅支持 1 小时及以下周期", "Needs an intraday period of 1 hour or less")}
                    </p>
                  )}
                  {([...SESSION_LEVEL_KEYS, "vwap"] as const).map((key) => (
                    <label className="im-level-row" key={key}>
                      <input
                        type="checkbox"
                        checked={sessionLevels[key]}
                        onChange={(event) =>
                          onSessionLevelsChange({ ...sessionLevels, [key]: event.target.checked })
                        }
                      />
                      {sessionLevelLabel(key)}
                    </label>
                  ))}
                  <label className="im-field">
                    {ui("开盘区间", "Opening range")}
                    <Select
                      aria-label={ui("开盘区间", "Opening range")}
                      value={String(sessionLevels.orMinutes)}
                      onValueChange={(value) =>
                        onSessionLevelsChange({ ...sessionLevels, orMinutes: Number(value) as OrMinutes })
                      }
                    >
                      {[5, 15, 30].map((minutes) => (
                        <SelectOption key={minutes} value={String(minutes)}>
                          {ui(`${minutes} 分钟`, `${minutes} min`)}
                        </SelectOption>
                      ))}
                    </Select>
                  </label>
                </fieldset>
              </section>
            ) : (
              <section
                id="im-settings"
                role="tabpanel"
                aria-labelledby="im-settings-tab"
                className="im-settings"
              >
                {!indicators.length ? (
                  <StateLine kind="empty" action={{ label: ui("添加指标", "Add indicator"), onClick: () => setTab("library") }}>{ui("尚未添加指标", "No indicators added")}</StateLine>
                ) : (
                  <>
                    <div
                      className="im-active-list"
                      aria-label={ui("已添加的指标", "Added indicators")}
                    >
                      {indicators.map((item) => (
                        <div
                          key={item.id}
                          className={`im-active-item${selected?.id === item.id ? " is-selected" : ""}`}
                        >
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            aria-label={`${item.enabled ? ui("隐藏", "Hide") : ui("显示", "Show")} ${indicatorName(item)}`}
                            aria-pressed={item.enabled}
                            onClick={() =>
                              onChange(
                                indicators.map((entry) =>
                                  entry.id === item.id
                                    ? { ...entry, enabled: !entry.enabled }
                                    : entry,
                                ),
                              )
                            }
                          >
                            {item.enabled ? (
                              <Eye size={16} />
                            ) : (
                              <EyeOff size={16} />
                            )}
                          </Button>
                          <button
                            type="button"
                            className="im-active-name"
                            aria-pressed={selected?.id === item.id}
                            onClick={() => setSelectedId(item.id)}
                          >
                            <span>{indicatorName(item)}</span>
                            <small>{item.kind.toUpperCase()}</small>
                            <ChevronRight size={14} />
                          </button>
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            aria-label={`${ui("删除", "Delete")} ${indicatorName(item)}`}
                            onClick={() =>
                              onChange(
                                indicators.filter(
                                  (entry) => entry.id !== item.id,
                                ),
                              )
                            }
                          >
                            <Trash2 size={15} />
                          </Button>
                        </div>
                      ))}
                    </div>
                    {selected && (
                      <div className="im-editor" key={selected.id}>
                        <div className="im-editor-heading">
                          <h3>{indicatorName(selected)}</h3>
                          <span>
                            <span
                              className="im-color-dot"
                              style={{ background: selected.color }}
                            />
                            {selected.enabled
                              ? ui("显示中", "Visible")
                              : ui("已隐藏", "Hidden")}
                          </span>
                        </div>
                        {selected.kind === "custom" && (
                          <>
                            <label className="im-field">
                              {ui("名称", "Name")}
                              <input
                                maxLength={60}
                                value={selected.name || ""}
                                onChange={(event) =>
                                  update({ name: event.target.value })
                                }
                              />
                            </label>
                            <label className="im-field im-expression">
                              {ui("公式", "Formula")}
                              <textarea
                                aria-label={ui("公式", "Formula")}
                                spellCheck={false}
                                maxLength={1000}
                                value={selected.expression || ""}
                                onChange={(event) =>
                                  update({ expression: event.target.value })
                                }
                                aria-describedby="im-formula-help"
                              />
                            </label>
                            <details
                              className="im-formula-help"
                              id="im-formula-help"
                            >
                              <summary>
                                {ui("公式语法", "Formula syntax")}
                              </summary>
                              <code>ema(close, 12) - ema(close, 26)</code>
                              <p>
                                {ui(
                                  "支持 OHLCV、sma、ema、wma、rsi、atr、highest、lowest、abs、min、max；非 Pine Script。",
                                  "Supports OHLCV, sma, ema, wma, rsi, atr, highest, lowest, abs, min and max. Not Pine Script.",
                                )}
                              </p>
                            </details>
                          </>
                        )}
                        <div className="im-fields">
                          {catalogItem?.params.map((param) => (
                            <label className="im-field" key={param.key}>
                              {param.label()}
                              <input
                                type="number"
                                min={param.min}
                                max={param.max}
                                step={param.step || 1}
                                value={
                                  drafts[`${selected.id}:${param.key}`] ??
                                  String(
                                    selected.params[param.key] ??
                                      param.defaultValue,
                                  )
                                }
                                onChange={(event) => {
                                  // Keep what is typed; only an in-range number reaches the chart, and blur clamps the rest.
                                  const text = event.currentTarget.value;
                                  const value = Number(text);
                                  setDrafts((previous) => ({
                                    ...previous,
                                    [`${selected.id}:${param.key}`]: text,
                                  }));
                                  if (
                                    text !== "" &&
                                    Number.isFinite(value) &&
                                    value >= param.min &&
                                    value <= param.max
                                  )
                                    update({
                                      params: {
                                        ...selected.params,
                                        [param.key]: value,
                                      },
                                    });
                                }}
                                onBlur={(event) => {
                                  const text = event.currentTarget.value;
                                  const value = Number(text);
                                  setDrafts((previous) => {
                                    const { [`${selected.id}:${param.key}`]: _draft, ...rest } = previous;
                                    return rest;
                                  });
                                  if (text !== "" && Number.isFinite(value))
                                    update({
                                      params: {
                                        ...selected.params,
                                        [param.key]: Math.max(
                                          param.min,
                                          Math.min(param.max, value),
                                        ),
                                      },
                                    });
                                }}
                              />
                            </label>
                          ))}
                          <label className="im-field">
                            {ui("价格来源", "Price source")}
                            <Select
                              aria-label={ui("价格来源", "Price source")}
                              value={selected.source || "close"}
                              onValueChange={(value) =>
                                update({
                                  source: value as IndicatorConfig["source"],
                                })
                              }
                            >
                              {SOURCES.map((source) => (
                                <SelectOption key={source} value={source}>
                                  {source.toUpperCase()}
                                </SelectOption>
                              ))}
                            </Select>
                          </label>
                          <label className="im-field">
                            {ui("颜色", "Color")}
                            <input
                              type="color"
                              value={selected.color}
                              onChange={(event) =>
                                update({ color: event.target.value })
                              }
                            />
                          </label>
                          {selected.kind === "custom" && (
                            <label className="im-field">
                              {ui("显示位置", "Placement")}
                              <Select
                                aria-label={ui("显示位置", "Placement")}
                                value={selected.pane || "separate"}
                                onValueChange={(value) =>
                                  update({
                                    pane: value as IndicatorConfig["pane"],
                                  })
                                }
                              >
                                <SelectOption value="overlay">
                                  {ui("主图", "Overlay")}
                                </SelectOption>
                                <SelectOption value="separate">
                                  {ui("副图", "Separate pane")}
                                </SelectOption>
                              </Select>
                            </label>
                          )}
                        </div>
                        <div className="im-preview" aria-live="polite">
                          <h4>{ui("数据预览", "Current data preview")}</h4>
                          {preview?.error ? (
                            <StateLine kind="error">{indicatorError(preview.error)}</StateLine>
                          ) : !bars.length ? (
                            <p>
                              {ui(
                                "加载 K 线后显示计算结果",
                                "Load chart data to preview",
                              )}
                            </p>
                          ) : (
                            <div className="im-preview-values">
                              {preview?.lines.map((line) => {
                                const point =
                                  line.points[line.points.length - 1];
                                return (
                                  <span key={line.key}>
                                    <small>{lineLabel(line)}</small>
                                    <strong>
                                      {point
                                        ? point.value.toLocaleString(
                                            getLang() === "en"
                                              ? "en-US"
                                              : "zh-CN",
                                            { maximumFractionDigits: 4 },
                                          )
                                        : "—"}
                                    </strong>
                                  </span>
                                );
                              })}
                            </div>
                          )}
                        </div>
                      </div>
                    )}
                  </>
                )}
              </section>
            )}
        </Dialog>,
        document.body,
      )}</OverlayPresence>
    </>
  );
}
