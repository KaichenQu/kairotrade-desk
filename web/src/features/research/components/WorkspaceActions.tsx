import { History, Plus } from 'lucide-react';
import { ui } from '../../../i18n';
import { Button } from '../../../components/ui/button';

interface Props {
  historyOpen: boolean;
  historyCount: number;
  onToggleHistory: () => void;
  onNewResearch: () => void;
}

export default function WorkspaceActions({ historyOpen, historyCount, onToggleHistory, onNewResearch }: Props) {
  return (
    <div className="rw-top-actions">
      <Button
        type="button"
        variant="ghost"
        size="sm"
        className="rw-top-button"
        onClick={onToggleHistory}
        aria-label={`${ui('最近研究', 'Recent research')}${historyCount ? ` ${historyCount}` : ''}`}
        aria-expanded={historyOpen}
        title={ui('最近研究', 'Recent research')}
      >
        <History size={16} aria-hidden="true" />
        {historyCount > 0 && <span className="rw-count">{historyCount}</span>}
      </Button>
      {/* The icon carries it; the name stays as the accessible name and the tooltip. */}
      <Button type="button" variant="ghost" size="icon" onClick={onNewResearch} aria-label={ui('新研究', 'New research')} title={ui('新研究', 'New research')}>
        <Plus size={17} aria-hidden="true" />
      </Button>
    </div>
  );
}
