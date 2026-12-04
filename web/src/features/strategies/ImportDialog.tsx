import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { useNavigate } from 'react-router-dom';
import { ui } from '../../i18n';
import { Dialog } from '../../components/ui/Dialog';
import { Button } from '../../components/ui/button';
import { ApiError } from '../../lib/apiOrigin';
import { IMPORT_MAX_BODY_BYTES, IMPORT_MAX_BYTES, byteLength, importStrategy } from '../../lib/strategies';
import '../../styles/strategies.css';

type Failure =
  | { kind: 'unsupported'; items: { construct: string; line: number }[] }
  | { kind: 'invalid'; errors: { zh: string; en: string }[] }
  | { kind: 'other'; message: string };

const FIELDS = [
  { name: 'url', label: () => ui('来源链接', 'Source link'), placeholder: 'https://' },
  { name: 'commit', label: () => ui('commit', 'Commit'), placeholder: '' },
  { name: 'path', label: () => ui('文件路径', 'File path'), placeholder: '' },
  { name: 'author', label: () => ui('作者', 'Author'), placeholder: '' },
  { name: 'license', label: () => ui('许可', 'License'), placeholder: '' },
] as const;
type FieldName = typeof FIELDS[number]['name'];

function failureOf(error: unknown): Failure {
  if (error instanceof ApiError && error.status === 422) {
    if (error.data.code === 'unsupported' && Array.isArray(error.data.unsupported)) return { kind: 'unsupported', items: error.data.unsupported as { construct: string; line: number }[] };
    if (error.data.code === 'invalid_definition' && Array.isArray(error.data.errors)) return { kind: 'invalid', errors: error.data.errors as { zh: string; en: string }[] };
  }
  // Inside the dialog a 503 is a failed import (the model call or the store), not a closed library.
  if (error instanceof ApiError && error.status === 503) return { kind: 'other', message: ui('导入暂时不可用，请稍后再试。', 'Import is unavailable right now. Try again later.') };
  return { kind: 'other', message: error instanceof Error ? error.message : ui('导入失败', 'Import failed') };
}

function Form({ id, pending, setPending, onClose }: { id: string; pending: boolean; setPending: (pending: boolean) => void; onClose: () => void }) {
  const navigate = useNavigate();
  const [script, setScript] = useState('');
  const [source, setSource] = useState<Record<FieldName, string>>({ url: '', commit: '', path: '', author: '', license: '' });
  const [submitted, setSubmitted] = useState(false);
  const [failure, setFailure] = useState<Failure | null>(null);
  const failureRef = useRef<HTMLDivElement>(null);
  // focus() would scroll the box flush to an edge; `nearest` with the box's scroll margin keeps the form in place.
  useEffect(() => {
    const box = failureRef.current;
    if (!failure || !box) return;
    box.focus({ preventScroll: true });
    box.scrollIntoView({ block: 'nearest' });
  }, [failure]);
  const bytes = byteLength(script);
  const body = { script, source: Object.fromEntries(FIELDS.map(({ name }) => [name, source[name].trim()])) as Record<FieldName, string> };
  const tooLarge = bytes > IMPORT_MAX_BYTES || byteLength(JSON.stringify(body)) > IMPORT_MAX_BODY_BYTES;
  const scriptError = tooLarge ? ui('源码超过 64 KB', 'The script is over 64 KB') : submitted && !script.trim() ? ui('请粘贴源码', 'Paste the script') : '';
  const urlError = submitted && source.url.trim() && !source.url.trim().startsWith('https://') ? ui('来源链接须以 https:// 开头', 'The source link must start with https://') : '';
  const fieldError = (name: FieldName) => (name === 'url' ? urlError : '');

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (pending) return;
    setSubmitted(true);
    if (!script.trim() || tooLarge || (source.url.trim() && !source.url.trim().startsWith('https://'))) return;
    setPending(true);
    setFailure(null);
    try {
      const { strategy } = await importStrategy(body);
      setPending(false);
      onClose();
      navigate(`/strategies/${encodeURIComponent(strategy.slug)}`);
    } catch (error) {
      setFailure(failureOf(error));
      setPending(false);
    }
  };

  return <>
    <form id={id} className="strategy-import" onSubmit={submit} noValidate>
      <div className="strategy-field">
        <label htmlFor={`${id}-script`}>{ui('源码', 'Script')}</label>
        <textarea id={`${id}-script`} className="ui-input strategy-textarea" rows={10} spellCheck={false} required value={script} disabled={pending} aria-invalid={!!scriptError || undefined} aria-describedby={`${id}-script-note`}
          onChange={event => setScript(event.target.value)} />
        <span id={`${id}-script-note`} className="strategy-field-line">
          <span className="strategy-error" role={scriptError ? 'alert' : undefined}>{scriptError}</span>
          <span className="strategy-count" data-over={bytes > IMPORT_MAX_BYTES || undefined}>{ui(`${bytes} / ${IMPORT_MAX_BYTES} 字节`, `${bytes} / ${IMPORT_MAX_BYTES} bytes`)}</span>
        </span>
      </div>
      {FIELDS.map(({ name, label, placeholder }) => {
        const error = fieldError(name);
        return <div key={name} className="strategy-field">
          <label htmlFor={`${id}-${name}`}>{label()}</label>
          <input id={`${id}-${name}`} className="ui-input" type="text" inputMode={name === 'url' ? 'url' : undefined} autoComplete="off" placeholder={placeholder} value={source[name]} disabled={pending}
            aria-invalid={!!error || undefined} aria-describedby={error ? `${id}-${name}-error` : undefined} onChange={event => setSource({ ...source, [name]: event.target.value })} />
          {error && <span id={`${id}-${name}-error`} className="strategy-error" role="alert">{error}</span>}
        </div>;
      })}
      {/* The busy submit button is disabled, which drops focus to <body>, outside the dialog's Tab loop; the failure takes focus back. */}
      {failure && <div ref={failureRef} className="strategy-failure-focus" tabIndex={-1}>
        {failure.kind === 'unsupported' && <div className="ui-well strategy-failure" role="alert">
          <p>{ui('以下写法暂不支持', 'These constructs are not supported')}</p>
          <ul>{failure.items.map(item => <li key={`${item.line}-${item.construct}`}><code>{item.construct}</code> {ui(`第 ${item.line} 行`, `line ${item.line}`)}</li>)}</ul>
        </div>}
        {failure.kind === 'invalid' && <div className="ui-well strategy-failure" role="alert">
          <p>{ui('定义未通过校验', 'The definition failed validation')}</p>
          <ul>{failure.errors.map((error, index) => <li key={index}>{ui(error.zh, error.en)}</li>)}</ul>
        </div>}
        {failure.kind === 'other' && <p className="strategy-error" role="alert">{failure.message}</p>}
      </div>}
    </form>
  </>;
}

export function ImportDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const id = useId();
  const [pending, setPending] = useState(false);
  const footer = <>
    <Button type="button" variant="outline" disabled={pending} onClick={onClose}>{ui('取消', 'Cancel')}</Button>
    <Button type="submit" form={id} aria-busy={pending}>{pending ? ui('正在导入', 'Importing') : ui('导入', 'Import')}</Button>
  </>;
  return <Dialog open={open} onClose={onClose} title={ui('导入策略', 'Import strategy')} size="lg" dismissible={!pending} footer={footer}>
    {open && <Form id={id} pending={pending} setPending={setPending} onClose={onClose} />}
  </Dialog>;
}
