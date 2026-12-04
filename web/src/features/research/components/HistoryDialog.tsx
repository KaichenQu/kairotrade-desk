import { useState } from 'react';
import type { SavedResearch } from '../../../lib/research';
import { setResearchHistory } from '../../../lib/researchRun';
import { ui } from '../../../i18n';
import Dialog from '../../../components/ui/Dialog';
import StateLine from '../../../components/ui/StateLine';
import RecentList, { savedResearchItems } from './RecentList';

interface Props {
  open: boolean;
  history: SavedResearch[];
  locale: string;
  running: boolean;
  runningWhy: { title?: string; 'aria-describedby'?: string };
  onOpen: (saved: SavedResearch) => void;
  onClose: () => void;
}

export default function HistoryDialog({ open, history, locale, running, runningWhy, onOpen, onClose }: Props) {
  const [deletedResearch, setDeletedResearch] = useState<{ item: SavedResearch; index: number } | null>(null);
  const items = savedResearchItems(history, locale, onOpen).map((entry, index) => ({
    ...entry,
    deleteLabel: `${ui('删除研究：', 'Delete research: ')}${entry.title}`,
    onDelete: () => {
      setDeletedResearch({ item: history[index], index });
      setResearchHistory((current) => current.filter((value) => value.id !== entry.id));
    },
  }));
  return (
    <Dialog open={open} onClose={onClose} title={ui('最近研究', 'Recent research')} className="rw-history" initialFocus="[data-dialog-close]">
      <p className="rw-small-note">
        <span>{history.length} / 20</span>
      </p>
      {history.length ? <RecentList items={items} disabled={running} disabledWhy={runningWhy} /> : <StateLine kind="empty">{ui('暂无研究记录', 'No research history yet')}</StateLine>}
      {deletedResearch && (
        <StateLine kind="empty" action={{ label: ui('撤销', 'Undo'), onClick: () => {
          const { item, index } = deletedResearch;
          setDeletedResearch(null);
          setResearchHistory((current) => [...current.slice(0, index), item, ...current.slice(index)]);
        } }}>{ui('研究记录已删除', 'Research record deleted')}</StateLine>
      )}
    </Dialog>
  );
}
