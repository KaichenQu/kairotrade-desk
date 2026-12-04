import { useId } from 'react';
import { ui } from '../i18n';
import { Dialog } from './ui/Dialog';
import { Button } from './ui/button';

export default function ConfirmDialog({ title, body, cancelLabel = ui('取消', 'Cancel'), confirmLabel, tone = 'danger', onCancel, onConfirm, busy = false }: {
  title: string; body?: string; cancelLabel?: string; confirmLabel: string; tone?: 'danger' | 'default'; onCancel: () => void; onConfirm: () => void; busy?: boolean;
}) {
  const id = useId();
  return <Dialog open closeButton={false} title={title} onClose={onCancel} role="alertdialog" size="sm" className="ui-confirm" dismissible={!busy} initialFocus={tone === 'danger' ? '[data-confirm-cancel]' : '[data-confirm-submit]'} aria-describedby={body ? id : undefined}
    footer={<>
      <Button type="button" variant="outline" data-confirm-cancel disabled={busy} onClick={onCancel}>{cancelLabel}</Button>
      <Button type="button" variant={tone === 'danger' ? 'danger' : 'default'} data-confirm-submit aria-busy={busy} onClick={onConfirm}>{confirmLabel}</Button>
    </>}>
    {body && <p id={id}>{body}</p>}
  </Dialog>;
}
