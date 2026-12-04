import { Search } from "lucide-react";
import { ui } from "../../../i18n";
import { periods } from "../deskLabels";

interface Props {
  symbolInput: string;
  setSymbolInput: (value: string) => void;
  submitInstrument: (event: React.FormEvent) => void;
}

export default function StudioCommandRow({
  symbolInput, setSymbolInput, submitInstrument,
}: Props) {
  return (
    <form className="studio-symbol-form" onSubmit={submitInstrument}>
      <Search size={15} />
      <label className="ui-visually-hidden" htmlFor="studio-symbol">
        {ui("股票代码", "Symbol")}
      </label>
      <input
        id="studio-symbol"
        value={symbolInput}
        onChange={(event) =>
          setSymbolInput(event.target.value.toUpperCase())
        }
        placeholder={ui("股票或期货代码", "Stock or futures symbol")}
        maxLength={30}
      />
      {/* Never disabled while a chart loads: a newer submit supersedes the pending one. */}
      <button type="submit" aria-label={ui("加载K线", "Load chart")}>
        {ui("加载", "Load")}
      </button>
    </form>
  );
}

export function StudioPeriods({ exchange, interval, usPeriodReason, onPeriod }: {
  exchange: string;
  interval: string;
  usPeriodReason: string;
  onPeriod: (interval: string) => void;
}) {
  return (
    <div className="studio-periods" role="group" aria-label={ui("K线周期", "Chart period")}>
      {exchange === "US" && <span id="studio-us-periods" className="ui-visually-hidden">{usPeriodReason}</span>}
      {periods().map((period) => (
        <button
          key={period.id}
          className={interval === period.id ? "selected" : ""}
          aria-pressed={interval === period.id}
          disabled={exchange === "US" && period.id !== "1d"}
          title={exchange === "US" && period.id !== "1d" ? usPeriodReason : undefined}
          aria-describedby={exchange === "US" && period.id !== "1d" ? "studio-us-periods" : undefined}
          onClick={() => onPeriod(period.id)}
        >
          {period.label}
        </button>
      ))}
    </div>
  );
}
