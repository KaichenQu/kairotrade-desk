import { ui } from '../../../i18n';
import { Button } from "../../../components/ui/button";
export default function JournalListFooter({ zh, rowsCount, loadedCount, hasMore, loading, onLoadMore }: {
  zh: boolean;
  rowsCount: number;
  loadedCount: number;
  hasMore: boolean;
  loading: boolean;
  onLoadMore: () => void;
}) {
  return (
    <div className="journal-list-footer">
      {ui(`显示 ${rowsCount} / 已加载 ${loadedCount} 条`, `Showing ${rowsCount} / loaded ${loadedCount}`, zh ? "zh" : "en")}
      {hasMore && (
        <Button variant="ghost" aria-busy={loading} onClick={onLoadMore}>
          {ui("加载更多", "Load more", zh ? "zh" : "en")}
        </Button>
      )}
    </div>
  );
}
