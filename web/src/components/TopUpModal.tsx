import { useEffect, useRef, useState, type ReactNode } from 'react'
import { ArrowLeftRight } from 'lucide-react'
import { createCheckoutSession, fetchBillingOptions, type BillingOptions, type PaymentMethod, type Plan } from '../lib/api'
import { useCredits } from '../contexts/CreditsContext'
import { formatKits, localDate, planMultiple, planName } from '../lib/money'
import { ui } from '../i18n'
import { Button, buttonVariants } from '@/components/ui/button'
import { Dialog } from '@/components/ui/Dialog'
import { useOverlayActive } from '@/components/ui/OverlayPresence'
import { StateLine } from '@/components/ui/StateLine'
import { Segmented } from '@/components/ui/Segmented'
import RedeemCode from './RedeemCode'

interface Props {
  onClose: () => void;
  t: (k: string) => string;
}

const METHOD_LABELS: Record<PaymentMethod, { label: () => string }> = {
  card: { label: () => ui('银行卡', 'Card') },
  wechat_pay: { label: () => ui('微信支付', 'WeChat Pay') },
  alipay: { label: () => ui('支付宝', 'Alipay') },
}

// Product reference rates are fixed CNY amounts per unit of foreign currency.
const REFERENCE_RATES = [{ currency: 'USD', yuan: 6.8 }, { currency: 'GBP', yuan: 8.8 }] as const
const RANK: Record<Plan, number> = { free: 0, pro: 1, max: 2 }
const yuan = (value: number) => `¥${new Intl.NumberFormat(ui('zh-CN', 'en-US'), { maximumFractionDigits: 2 }).format(value)}`

export default function TopUpModal({ onClose }: Props) {
  const overlayActive = useOverlayActive()
  const { credits, refresh, topUpSection } = useCredits()
  const [options, setOptions] = useState<BillingOptions | null>(null)
  const [selectedPack, setSelectedPack] = useState('')
  const [selectedMethod, setSelectedMethod] = useState<PaymentMethod | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [customAmount, setCustomAmount] = useState('')
  const [showCheckout, setShowCheckout] = useState(false)
  const [showConversion, setShowConversion] = useState(false)
  const [redeeming, setRedeeming] = useState(false)

  useEffect(() => {
    if (!overlayActive) return
    let active = true
    fetchBillingOptions().then(value => {
      if (!active) return
      setOptions(value)
      setSelectedPack(value.packs[0]?.id || '')
      setSelectedMethod(value.payments?.configured ? value.payments.methods[0] || null : null)
    }).catch(failure => {
      if (active) setError(failure instanceof Error ? failure.message : ui('充值选项暂不可用', 'Payment options are unavailable'))
    })
    refresh()
    return () => { active = false }
  }, [refresh, overlayActive])

  const wallet = credits?.currency === 'CNY' ? formatKits(credits.balanceUnits, credits.unitsPerYuan, false, 2) : null
  const methods = options?.payments?.configured ? options.payments.methods.filter(method => method in METHOD_LABELS) : []
  const pack = options?.packs.find(item => item.id === selectedPack)
  const custom = selectedPack === 'custom'
  const validCustom = /^\d{1,6}$/.test(customAmount) && Number(customAmount) >= 5 && Number(customAmount) <= 999999
  const amount = custom ? validCustom ? Number(customAmount) * 100 : null : pack?.amount ?? null
  const checkoutPack = custom && amount !== null ? `wallet_cny_${amount}` : selectedPack
  const paymentsOn = Boolean(options?.payments?.configured)
  const afdianUrl = options?.afdianUrl?.trim() || ''
  const offers = Array.isArray(options?.plans) ? options.plans : null
  const current: Plan | null = credits ? credits.plan === 'pro' || credits.plan === 'max' ? credits.plan : 'free' : null
  const until = current && current !== 'free' ? localDate(credits?.planExpiresAt) : null
  const basicDaily = options?.basic?.dailyFlash ?? credits?.dailyFreeQuestionsLimit
  // The one filled button is the plan right above the user's own; Max has none.
  const next: Plan | null = current === 'max' ? null : current === 'pro' ? 'max' : 'pro'
  const canPay = Boolean(credits?.enabled && paymentsOn && amount !== null && selectedMethod && methods.includes(selectedMethod) && !loading)

  // Opened at Max (a 403 PLAN_REQUIRED): the well exists only once the options have loaded.
  useEffect(() => {
    if (!overlayActive || topUpSection !== 'max' || !options) return
    const max = document.getElementById('plan-max')
    max?.scrollIntoView({ block: 'start' })
    max?.focus({ preventScroll: true })
  }, [topUpSection, options, overlayActive])

  // Opening the card form (or its converter) grows the body past the fold; bring the pay button into view.
  const checkoutRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!overlayActive || !showCheckout) return
    const smooth = !window.matchMedia('(prefers-reduced-motion: reduce)').matches
    checkoutRef.current?.scrollIntoView(smooth ? { block: 'nearest', behavior: 'smooth' } : { block: 'nearest' })
  }, [showCheckout, showConversion, overlayActive])

  async function handleBuy() {
    if (!canPay || !selectedMethod) return
    setLoading(true)
    setError('')
    try {
      const url = await createCheckoutSession(checkoutPack, selectedMethod)
      const checkout = new URL(url)
      if (checkout.protocol !== 'https:') throw new Error(ui('支付链接无效', 'Invalid checkout URL'))
      window.location.href = checkout.href
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : ui('支付暂不可用，稍后再试', 'Checkout is unavailable; try again later'))
      setLoading(false)
    }
  }

  function openModelSettings() {
    onClose()
    window.dispatchEvent(new CustomEvent('kairo:open-settings', { detail: { section: 'model' } }))
  }

  // Basic is never bought; the current plan and those below it have no action (the badge marks the current one).
  function action(id: Plan, primary: boolean): ReactNode {
    const name = planName(id)
    if (id === 'free' || (current && RANK[id] <= RANK[current])) return <span className="plan-action-none" />
    if (!afdianUrl) return <Button variant={primary ? 'default' : 'outline'} disabled>{ui('暂未开放', 'Not open yet')}</Button>
    return <a className={buttonVariants({ variant: primary ? 'default' : 'outline' })} href={afdianUrl} target="_blank" rel="noopener noreferrer"
      aria-label={ui(`在爱发电开通 ${name}，新窗口`, `Get ${name} on afdian, opens in a new tab`)}>{ui('开通', 'Get')}</a>
  }

  function plan(id: Plan, price: number, rows: [string, string | null][]) {
    const name = planName(id)
    const own = id === current
    if (own) rows = [...rows, [ui('到期', 'Expires'), until]]
    return (
      <section key={id} id={`plan-${id}`} className="plan" aria-labelledby={`plan-${id}-name`} tabIndex={id === 'max' ? -1 : undefined} data-mk-spot="">
        <span className="ui-card-decoration" aria-hidden="true">
          <span className="ui-card-backplate" data-mk="tilt" data-mk-max="4" data-mk-backplate="" />
        </span>
        <div className="plan-name">
          <h3 id={`plan-${id}-name`}>{name}</h3>
          {own && <span className="ui-badge" data-tone="accent"><span aria-hidden="true">{ui('当前', 'Current')}</span><span className="ui-visually-hidden">{ui('当前订阅', 'Current plan')}</span></span>}
        </div>
        <p className="plan-price"><span className="plan-amount tabular-nums">{yuan(price)}</span>{id !== 'free' && <span className="plan-unit">{period}</span>}</p>
        <dl className="plan-rows">
          {rows.filter((row): row is [string, string] => row[1] !== null).map(([label, value]) => (
            <div key={label}><dt>{label}</dt><dd className={value === 'kairo-high' ? 'plan-hi' : undefined}>{value}</dd></div>
          ))}
        </dl>
        {action(id, id === next)}
      </section>
    )
  }

  const chat = ui('聊天', 'Chat'), analysis = ui('分析', 'Analysis')
  const pro = offers?.find(item => item.id === 'pro')
  const max = offers?.find(item => item.id === 'max')
  const period = ui('/月', '/mo')
  const plans: { id: Plan; price: number; rows: [string, string | null][] }[] = [
    { id: 'free', price: options?.basic?.priceCny ?? 0, rows: [[chat, 'Basic'], [analysis, 'kairo-low']] },
  ]
  if (pro) plans.push({ id: 'pro', price: pro.priceCny, rows: [[chat, planMultiple(pro.dailyFlash, basicDaily)], [analysis, 'kairo-high']] })
  if (max) plans.push({ id: 'max', price: max.priceCny, rows: [[chat, planMultiple(max.dailyFlash, basicDaily)], [analysis, 'kairo-high'], [ui('聊天模型', 'Chat model'), 'kairo-high']] })

  return (
    <Dialog open onClose={onClose} title={ui('订阅', 'Plans')} size="lg" className="plans-dialog" dismissible={!loading && !redeeming}>
      {!options && !error && <StateLine kind="loading">{ui('读取中…', 'Loading…')}</StateLine>}
      {offers && (
        <>
          <dl className="plans-price-summary">
            {plans.map(({ id, price }) => <div key={id}>
              <dt>{planName(id)}</dt>
              <dd><strong className="tabular-nums">{yuan(price)}</strong>{id !== 'free' && <span className="plan-unit">{period}</span>}</dd>
            </div>)}
          </dl>
          <div className="plans" data-mk="spotlight">
            {plans.map(({ id, price, rows }) => plan(id, price, rows))}
          </div>
          <RedeemCode onPendingChange={setRedeeming} />
        </>
      )}
      {options && (
        <div className="plans-wallet">
          <strong className="tabular-nums">{wallet ?? '—'}</strong>
          <span>Kits</span>
          {paymentsOn
            ? <Button variant="outline" aria-expanded={showCheckout} aria-controls="plans-checkout" onClick={() => setShowCheckout(value => !value)}>{ui('充值', 'Top up')}</Button>
            : afdianUrl && options.packs.filter(item => item.id !== 'custom').map(item => {
                const price = yuan(item.amount / 100)
                const kits = `${new Intl.NumberFormat(ui('zh-CN', 'en-US')).format(item.amount)} Kits`
                return <a key={item.id} className={buttonVariants({ variant: 'outline' })} href={afdianUrl} target="_blank" rel="noopener noreferrer"
                  aria-label={ui(`在爱发电充 ${price}，${kits}，新窗口`, `Add ${price} on afdian, ${kits}, opens in a new tab`)}>{ui(`充 ${price}`, `Add ${price}`)}</a>
              })}
        </div>
      )}
      {options && !offers && !paymentsOn && !afdianUrl && <p className="plans-notice" role="status">{ui('充值暂未开放', 'Top-up is not available yet')}</p>}
      {options && paymentsOn && showCheckout && (
        <div className="plans-checkout" id="plans-checkout" ref={checkoutRef}>
          <div className="topup-amount-heading">
            <span>{ui('充值金额', 'Amount')}</span>
            <Button variant="ghost" size="sm" aria-expanded={showConversion} aria-controls="topup-conversion" onClick={() => setShowConversion(value => !value)}>
              <ArrowLeftRight size={16} aria-hidden="true" />
              {ui('汇率换算', 'Convert currency')}
            </Button>
          </div>
          <div className="topup-fieldset">
            <Segmented label={ui('充值金额', 'Amount')} value={selectedPack} onChange={setSelectedPack}
              items={[...options.packs.map(item => ({ value: item.id, label: yuan(item.amount / 100) })), { value: 'custom', label: ui('自定义', 'Custom') }]} />
            {custom && (
              <div className="topup-custom">
                <label htmlFor="topup-custom-amount">{ui('自定义金额（人民币）', 'Custom amount (CNY)')}</label>
                <input id="topup-custom-amount" className="ui-input" type="text" inputMode="numeric" autoComplete="off" maxLength={6} value={customAmount} onChange={event => setCustomAmount(event.target.value)} placeholder={ui('最低 ¥5，整数金额', 'Whole yuan, minimum ¥5')} aria-invalid={Boolean(customAmount && !validCustom)} aria-describedby="topup-custom-hint" />
                <span id="topup-custom-hint">{customAmount && !validCustom ? ui('请输入 ¥5–¥999,999 之间的整数', 'Enter a whole amount from ¥5 to ¥999,999') : ui('最低 ¥5，按整数金额充值', 'Minimum ¥5, whole yuan only')}</span>
              </div>
            )}
            {amount !== null && <p className="topup-kits-preview tabular-nums">{ui('到账', 'You receive')} {new Intl.NumberFormat(ui('zh-CN', 'en-US')).format(amount)} Kits</p>}
          </div>
          {showConversion && (
            <div className="topup-conversion" id="topup-conversion" role="region" aria-label={ui('固定汇率换算', 'Fixed-rate conversion')}>
              {REFERENCE_RATES.map(rate => (
                <div key={rate.currency}>
                  <span>{rate.currency}</span>
                  <output className="tabular-nums" aria-label={rate.currency}>{amount === null ? '—' : new Intl.NumberFormat(ui('zh-CN', 'en-US'), { style: 'currency', currency: rate.currency, currencyDisplay: 'narrowSymbol' }).format(amount / 100 / rate.yuan)}</output>
                  <small>{ui('固定汇率', 'Fixed rate')} 1 {rate.currency} = ¥{rate.yuan}</small>
                </div>
              ))}
            </div>
          )}
          <div className="topup-fieldset">
            <p className="topup-label">{ui('支付方式', 'Payment method')}</p>
            {methods.length > 0
              ? <Segmented label={ui('支付方式', 'Payment method')} value={selectedMethod || ''} onChange={value => setSelectedMethod(value as PaymentMethod)}
                  items={methods.map(method => ({ value: method, label: METHOD_LABELS[method].label() }))} />
              : <StateLine kind="empty">{ui('暂无可用的支付方式', 'No payment method is available')}</StateLine>}
          </div>
          <div className="topup-checkout-row">
            <span className="tabular-nums">{amount !== null ? '¥' + (amount / 100).toFixed(2) : '—'}</span>
            <Button onClick={() => void handleBuy()} disabled={!canPay} aria-busy={loading || undefined}>{loading ? ui('跳转中…', 'Opening…') : ui('前往支付', 'Continue to payment')}</Button>
          </div>
        </div>
      )}
      {error && <p className="plans-error" role="alert">{error}</p>}
      {options && <div className="plans-byok"><button type="button" className="plans-link" disabled={redeeming || loading} onClick={openModelSettings}>{ui('自带 API 免费', 'Your own API is free')}</button></div>}
    </Dialog>
  )
}
