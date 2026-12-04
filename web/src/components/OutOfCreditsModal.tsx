import { useCredits } from '../contexts/CreditsContext'
import { Button } from '@/components/ui/button'
import { Dialog } from '@/components/ui/Dialog'
import { formatKits, freeResetText, planName } from '../lib/money'
import { ui } from '../i18n'

interface Props {
  balance: number;
  need: number;
  balanceUnits?: number;
  needUnits?: number;
  onClose: () => void;
  t: (k: string) => string;
}

// Splits the i18n template on its {balance}/{need} placeholders and wraps
// the substituted numbers in a mono span, without altering the i18n key.
function renderOocBody(template: string, balance: number, need: number) {
  return template.split(/(\{balance\}|\{need\})/g).map((part, i) => {
    if (part === '{balance}') return <span key={i} className="ooc-num tabular-nums">{balance * 10} Kits</span>
    if (part === '{need}') return <span key={i} className="ooc-num tabular-nums">{need * 10} Kits</span>
    return <span key={i}>{part}</span>
  })
}

export default function OutOfCreditsModal({ balance, need, balanceUnits, needUnits, onClose, t }: Props) {
  const { credits, openTopUp } = useCredits()
  const unitsPerYuan = credits?.unitsPerYuan ?? 100000000
  const wallet = formatKits(balanceUnits, unitsPerYuan, true, 2)
  const required = formatKits(needUnits, unitsPerYuan)

  const remaining = credits?.freeQuestionsRemaining
  const limit = credits?.dailyFreeQuestionsLimit
  const hasQuota = Number.isInteger(remaining) && Number.isInteger(limit)
  const paid = credits?.plan === 'pro' || credits?.plan === 'max'
  // A paid plan reaches this only at the daily safety cap; it then falls through to Basic and Kits.
  const planUsedUp = paid && credits?.planFlashRemaining === 0
  const reset = freeResetText(credits?.freeResetAt)
  const amounts = Boolean(need || needUnits) && wallet !== null && required !== null

  function handleTopUp() {
    onClose()
    openTopUp()
  }

  function handleOwnApi() {
    onClose()
    window.dispatchEvent(new CustomEvent('kairo:open-settings', { detail: { section: 'model' } }))
  }

  return (
    <Dialog open onClose={onClose} title={t('outOfPips') || 'Insufficient balance'} size="sm" className="out-of-credits-modal" initialFocus="[data-autofocus]"
      footer={<>
        <Button variant="ghost" onClick={onClose}>{t('cancel') || 'Cancel'}</Button>
        <Button variant="outline" onClick={handleTopUp}>{t('topUpNow') || 'Add funds'}</Button>
        <Button data-autofocus onClick={handleOwnApi}>{ui('使用自带 API', 'Use your own API')}</Button>
      </>}>
      {!amounts && Boolean(need || needUnits) && (
        <p className="ooc-body">
          {t('outOfPipsDesc')
            ? renderOocBody(t('outOfPipsDesc'), balance, need)
            : <>Available {balance * 10} Kits; this request needs {need * 10} Kits.</>
          }
        </p>
      )}
      {planUsedUp && (
        <p className="ooc-body">{ui(`今日 ${planName(credits?.plan)} 额度已用完，之后按 Basic 和 Kits 计。`, `Today's ${planName(credits?.plan)} allowance is used up; further chats use Basic and Kits.`)}</p>
      )}
      {(amounts || hasQuota) && (
        <dl className="ooc-rows">
          {/* The spaces between dt and dd keep the read-out text "今日 Basic 0/10". */}
          {amounts && <>
            <div><dt>{ui('可用', 'Available')}</dt> <dd>{wallet}</dd></div>
            <div><dt>{ui('本次请求需要', 'This request needs')}</dt> <dd>{required}</dd></div>
          </>}
          {hasQuota && <div><dt>{ui('今日 Basic', 'Basic today')}</dt> <dd>{remaining}/{limit}{reset && <small>{reset}</small>}</dd></div>}
        </dl>
      )}
    </Dialog>
  )
}
