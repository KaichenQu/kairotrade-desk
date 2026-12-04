import { useCredits } from '../contexts/CreditsContext'
import { ui } from '../i18n'
import { creditsBadge, formatKits, freeResetText, localDate } from '../lib/money'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

export default function CreditsBadge() {
  const { credits, setShowTopUp } = useCredits()
  if (!credits) return null

  const badge = creditsBadge(credits)
  const wallet = credits.currency === 'CNY' ? formatKits(credits.balanceUnits, credits.unitsPerYuan, true, 2) : null
  const until = badge.paid ? localDate(credits.planExpiresAt) : null
  const reset = badge.count ? freeResetText(credits.freeResetAt) : null
  const noWallet = credits.balanceUnits !== undefined ? credits.balanceUnits === 0 : (credits.balance ?? 0) === 0
  const low = !badge.paid && credits.enabled && credits.freeQuestionsRemaining === 0 && !badge.gift && noWallet
  const title = [
    badge.count && ui(`今日 ${badge.count}`, `Today ${badge.count}`),
    badge.gift !== null && ui(`新用户赠送 ${badge.gift}/${credits.welcomeQuestionsLimit}`, `Welcome chats ${badge.gift}/${credits.welcomeQuestionsLimit}`),
    wallet ?? 'Kits —',
    reset,
    until && ui(`${badge.plan} 到期 ${until}`, `${badge.plan} until ${until}`),
  ].filter(Boolean).join(ui('；', '; '))

  return (
    <Button
      variant="ghost"
      size="sm"
      className={cn('credits-badge', low && 'credits-low bg-[var(--warn-bg)] text-[var(--warn)]')}
      onClick={() => setShowTopUp(true)}
      title={title}
    >
      <span className="ui-badge credits-plan" data-tone={badge.paid ? 'accent' : undefined} data-paid={badge.paid || undefined}>{badge.plan}</span>
      {badge.count && <>{' '}<span className="credits-count tabular-nums">{badge.count}</span></>}
      {badge.gift !== null && <>{' '}<span className="credits-gift">{ui(`赠送 ${badge.gift}`, `Gift ${badge.gift}`)}</span></>}
    </Button>
  )
}
