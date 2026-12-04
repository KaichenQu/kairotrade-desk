import { useEffect, useId, useLayoutEffect, useRef, useState, type FormEvent } from 'react'
import { Check, CircleAlert } from 'lucide-react'
import { redeemCode } from '../lib/api'
import { ApiError } from '../lib/apiOrigin'
import { REDEEM_COPY } from '../lib/errorCopy'
import { useCredits } from '../contexts/CreditsContext'
import { completeRedeemCode, formatRedeemInput, normalizeRedeemCode } from '../lib/redeem'
import { ui } from '../i18n'
import { Button } from '@/components/ui/button'
import { motionKit } from '../lib/motionKit'
import { feedback, fieldError, toast } from './ui/Motion'

// onPendingChange lets the hosting dialog refuse dismissal while a redemption is in flight.
export default function RedeemCode({ onPendingChange }: { onPendingChange?: (pending: boolean) => void }) {
  const { refresh } = useCredits()
  const inputId = useId()
  const errorId = useId()
  const inputRef = useRef<HTMLInputElement>(null)
  const buttonRef = useRef<HTMLButtonElement>(null)
  const doneRef = useRef<HTMLParagraphElement>(null)
  const errorRef = useRef<HTMLSpanElement>(null)
  // State lags one render behind a paste that completes the code while a click is queued; the ref does not.
  const inFlight = useRef(false)
  const [value, setValue] = useState('')
  const [pending, setPending] = useState(false)
  const [done, setDone] = useState('')
  const [showCheck, setShowCheck] = useState(false)
  const [error, setError] = useState('')
  const kitAvailable = Boolean(motionKit())
  // Success removes the field, so focus moves to the line that replaced it instead of the page body.
  useEffect(() => { if (done) doneRef.current?.focus() }, [done])
  useEffect(() => {
    if (!showCheck) return
    // Match the kit's success hold, including under reduced motion.
    const timer = window.setTimeout(() => setShowCheck(false), 1600)
    return () => window.clearTimeout(timer)
  }, [showCheck])
  useLayoutEffect(() => {
    const input = inputRef.current
    const slot = errorRef.current
    if (!input || !slot) return
    if (kitAvailable) fieldError(input, error)
    else slot.toggleAttribute('data-open', Boolean(error))
    if (!kitAvailable || !error) slot.textContent = error
  }, [error, kitAvailable])

  async function redeem(code: string) {
    if (inFlight.current) return
    inFlight.current = true
    let inModal = false
    try {
      // Set beside setPending/setDone, not from an effect, so the host's dismissible flag commits in the same render
      // as the result line; an effect lagged a render behind and swallowed an Escape pressed on 已到账.
      setPending(true)
      onPendingChange?.(true)
      setError('')
      const button = buttonRef.current
      // Plans and Settings open their native dialogs with showModal().
      inModal = Boolean(button?.closest('dialog[open]'))
      const operation = redeemCode(code)
      const reply = await (button ? feedback(button, operation) : operation)
      refresh()
      // The backend fills `plan` from the account's current state on every reply, so the message follows `kind`.
      const kits = new Intl.NumberFormat(ui('zh-CN', 'en-US')).format(reply.kitsAdded ?? 0)
      const plan = reply.kind === 'max_month' ? 'Max' : 'Pro'
      setShowCheck(Boolean(button && kitAvailable))
      setDone(reply.kind === 'kits_10' || reply.kind === 'kits_100' ? ui(`已到账 ${kits} Kits`, `${kits} Kits added`) : ui(`已开通 ${plan}`, `${plan} activated`))
      // The inline status is visible and announced inside the native modal's top layer.
      if (!inModal) toast(ui('兑换已完成', 'Redeemed'), 'success')
    } catch (failure) {
      const code = failure instanceof ApiError ? failure.code : undefined
      setError((code && REDEEM_COPY[code]?.()) || (failure instanceof Error ? failure.message : ui('兑换失败', 'Redeem failed')))
      if (!inModal) toast(ui('兑换失败', 'Redemption failed'), 'error')
      // The busy button was disabled under the cursor; return focus to the field instead of the page body.
      if (!inputRef.current?.form?.contains(document.activeElement)) inputRef.current?.focus()
    } finally {
      inFlight.current = false
      setPending(false)
      onPendingChange?.(false)
    }
  }

  function submit(event: FormEvent) {
    event.preventDefault()
    if (inFlight.current || !value.trim()) return
    const code = normalizeRedeemCode(value)
    if (code) void redeem(code)
    else setError(ui('兑换码格式不对，应为 KT- 加 12 位字符', 'Invalid format: KT- followed by 12 characters'))
  }

  // A change that yields a complete code different from the previous one submits once: typing the twelfth character,
  // or pasting a new code over an old one. An unchanged code never re-fires.
  function change(next: string) {
    const formatted = formatRedeemInput(next)
    const code = completeRedeemCode(formatted)
    const fires = code !== null && code !== completeRedeemCode(value)
    setValue(formatted)
    setError('')
    if (fires) void redeem(code)
  }

  return (
    <form className="redeem" data-done={done ? '' : undefined} onSubmit={submit}>
      {!done && <>
        <label htmlFor={inputId}>{ui('兑换码', 'Redeem code')}</label>
        <input ref={inputRef} id={inputId} className="ui-input" type="text" value={value} readOnly={pending} onChange={event => change(event.target.value)} placeholder="KT-XXXX-XXXX-XXXX" autoComplete="off" spellCheck={false} autoCapitalize="characters" aria-invalid={Boolean(error)} aria-describedby={errorId} />
      </>}
      {(!done || showCheck) && <Button ref={buttonRef} type="submit" variant="outline" data-mk="ripple feedback" disabled={pending || Boolean(done)} aria-busy={!kitAvailable && pending || undefined} aria-disabled={!value.trim() || undefined} aria-hidden={Boolean(done) || undefined} className="redeem-submit aria-disabled:opacity-50">
        <span>{ui('兑换', 'Redeem')}</span>
      </Button>}
      <p ref={doneRef} className="redeem-msg redeem-ok" role="status" aria-live="polite" tabIndex={-1}>{done && <><Check size={16} aria-hidden="true" />{done}</>}</p>
      {!done && <p className="redeem-msg redeem-error" role="alert" aria-hidden={!error || undefined}>
        <CircleAlert size={16} aria-hidden="true" /><span id={errorId} ref={errorRef} data-mk-error="" />
      </p>}
    </form>
  )
}
