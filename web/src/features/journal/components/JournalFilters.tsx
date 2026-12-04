import { ui } from '../../../i18n';
import { Search } from "lucide-react";
import { Select, SelectOption } from "../../../components/ui/Select";
import { NOTE_DIRECTIONS } from "../../../lib/journal";
import { ENTRY_TYPES } from "../journalFormat";

export default function JournalFilters({ zh, isJournal, query, setQuery, typeFilter, setTypeFilter, directionFilter, setDirectionFilter, entryLabels, directionLabels }: {
  zh: boolean;
  isJournal: boolean;
  query: string;
  setQuery: (query: string) => void;
  typeFilter: string;
  setTypeFilter: (value: string) => void;
  directionFilter: string;
  setDirectionFilter: (value: string) => void;
  entryLabels: Record<string, string>;
  directionLabels: Record<string, string>;
}) {
  return (
    <div className="journal-filters">
      <label className="journal-search">
        <Search size={16} aria-hidden="true" />
        <input
          type="search"
          aria-label={ui("搜索当前记录", "Search loaded records", zh ? "zh" : "en")}
          placeholder={
            ui("搜索标的或日志内容", "Search symbols or entries", zh ? "zh" : "en")
          }
          value={query}
          onChange={(event) => setQuery(event.target.value)}
        />
      </label>
      {isJournal ? (
        <Select
          aria-label={ui("筛选日志类型", "Filter entry type", zh ? "zh" : "en")}
          value={typeFilter}
          onValueChange={(selectedValue) =>
            setTypeFilter(selectedValue)
          }
        >
          <SelectOption value="all">
            {ui("全部类型", "All types", zh ? "zh" : "en")}
          </SelectOption>
          {ENTRY_TYPES.map((type) => (
            <SelectOption key={type} value={type}>
              {entryLabels[type]}
            </SelectOption>
          ))}
        </Select>
      ) : (
        <Select
          aria-label={ui("筛选笔记方向", "Filter note direction", zh ? "zh" : "en")}
          value={directionFilter}
          onValueChange={(selectedValue) =>
            setDirectionFilter(selectedValue)
          }
        >
          <SelectOption value="all">
            {ui("全部方向", "All directions", zh ? "zh" : "en")}
          </SelectOption>
          {NOTE_DIRECTIONS.map((direction) => (
            <SelectOption key={direction} value={direction}>
              {directionLabels[direction]}
            </SelectOption>
          ))}
        </Select>
      )}
    </div>
  );
}
