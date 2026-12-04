import { useEffect, useState } from 'react';
import BrandMark from './BrandMark';
import { StateLine } from './ui/StateLine';
import { Button, buttonVariants } from './ui/button';
import { authText as a, completeAuthCallback, friendlyAuthError, isVerifierError, type AuthCallbackResult } from '../lib/auth';
import { supabase } from '../lib/supabase';

interface Props { onComplete?: (path: string) => void }

export default function AuthCallback({ onComplete }: Props) {
  const [result, setResult] = useState<AuthCallbackResult | null>(null);
  const [error, setError] = useState('');
  const [verifierMissing, setVerifierMissing] = useState(false);
  const [loading, setLoading] = useState(true);
  const [password, setPassword] = useState('');
  const [confirm, setConfirm] = useState('');
  const [saved, setSaved] = useState(false);
  const complete = (path: string) => onComplete ? onComplete(path) : window.location.replace(path);

  useEffect(() => {
    let active = true;
    completeAuthCallback().then(value => {
      if (!active) return;
      window.history.replaceState(null, '', `/auth/callback${value.recovery ? '?recovery=1' : ''}`);
      if (value.recovery) setResult(value);
      else complete(value.next);
    }).catch(err => {
      if (!active) return;
      window.history.replaceState(null, '', '/auth/callback');
      setVerifierMissing(isVerifierError(err));
      setError(!supabase ? a('unavailable') : friendlyAuthError(err));
    }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
    // The one-time exchange belongs to this callback mount, not parent renders.
  }, []);

  const updatePassword = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!supabase || !result || loading) return;
    if (password !== confirm) { setError(a('mismatch')); return; }
    setError(''); setLoading(true);
    try {
      const response = await supabase.auth.updateUser({ password });
      if (response.error) throw response.error;
      if (!response.data.user) throw new Error('Password update failed');
      setPassword(''); setConfirm(''); setSaved(true);
    } catch (err) { setError(friendlyAuthError(err)); }
    finally { setLoading(false); }
  };

  return <div className="login-page">
    <section className="auth-modal" aria-labelledby="auth-callback-title" aria-busy={loading}>
      <div className="auth-brand"><BrandMark size={38} /><b>KairoTrade</b></div>
      <h1 id="auth-callback-title">{result?.recovery ? a('reset') : a('signin')}</h1>
      {loading && !result && <StateLine kind="loading">{a('checking')}</StateLine>}
      {result?.recovery && !saved && <>
        <form onSubmit={updatePassword}>
          <label htmlFor="auth-new-password">{a('newPassword')}</label>
          <input id="auth-new-password" type="password" autoComplete="new-password" required minLength={8} placeholder={a('passwordHint')} value={password} disabled={loading} onChange={event => setPassword(event.target.value)} />
          <label htmlFor="auth-confirm-password">{a('confirmPassword')}</label>
          <input id="auth-confirm-password" type="password" autoComplete="new-password" required minLength={8} value={confirm} disabled={loading} onChange={event => setConfirm(event.target.value)} />
          <Button type="submit" className="auth-submit" aria-busy={loading || undefined}>{a(loading ? 'working' : 'updatePassword')}</Button>
        </form>
      </>}
      {saved && <><p className="login-notice" role="status">{a('saved')}</p><Button className="auth-submit" type="button" onClick={() => complete(result!.next)}>{a('continue')}</Button></>}
      {error && <p className="login-error" role="alert">{error}{verifierMissing && <><br />{a('verifierHint')}</>}</p>}
      {!loading && !saved && <a className={buttonVariants({ variant: 'ghost', size: 'sm', className: 'login-bypass mx-auto flex w-fit' })} href="/login">{a(verifierMissing ? 'resend' : 'back')}</a>}
    </section>
  </div>;
}
