import { Capacitor } from '@capacitor/core';
import type { GoTrueClient, Session } from '@supabase/auth-js';
import { ui } from '../i18n';
import { supabase } from './supabase';
import { KEYS, physicalKey, removeAuthSession, storageArea } from './storage';

const COPY = {
  signin: () => ui('登录工作台', 'Sign in to your desk'),
  create: () => ui('创建账户', 'Create your account'),
  reset: () => ui('重置密码', 'Reset password'),
  google: () => ui('使用 Google 继续', 'Continue with Google'),
  apple: () => ui('使用 Apple 继续', 'Continue with Apple'),
  or: () => ui('或使用邮箱', 'Or use email'),
  email: () => ui('邮箱地址', 'Email address'),
  password: () => ui('密码', 'Password'),
  newPassword: () => ui('新密码', 'New password'),
  confirmPassword: () => ui('确认新密码', 'Confirm new password'),
  passwordHint: () => ui('至少 8 个字符', 'At least 8 characters'),
  show: () => ui('显示密码', 'Show password'),
  hide: () => ui('隐藏密码', 'Hide password'),
  forgot: () => ui('忘记密码？', 'Forgot password?'),
  sendReset: () => ui('发送重置邮件', 'Send reset email'),
  back: () => ui('返回登录', 'Back to sign in'),
  newAccount: () => ui('还没有账户？', 'New to KairoTrade?'),
  existingAccount: () => ui('已有账户？', 'Already have an account?'),
  working: () => ui('正在处理…', 'Working…'),
  checking: () => ui('正在验证登录信息…', 'Verifying your sign-in…'),
  signupNotice: () => ui('请查收确认邮件。', 'Check your email for the confirmation link.'),
  resetNotice: () => ui('若邮箱已注册，请查收重置邮件。', 'If registered, check your email for the reset link.'),
  missingEmail: () => ui('请填写有效邮箱地址。', 'Enter a valid email address.'),
  mismatch: () => ui('两次输入的密码不一致。', 'The passwords do not match.'),
  saved: () => ui('密码已更新。', 'Password updated.'),
  updatePassword: () => ui('保存新密码', 'Save new password'),
  continue: () => ui('进入工作台', 'Enter workspace'),
  unavailable: () => ui('登录服务未配置', 'Sign-in is not configured'),
  invalid: () => ui('邮箱或密码不正确。', 'Incorrect email or password.'),
  unconfirmed: () => ui('请先验证邮箱。', 'Confirm your email first.'),
  disabled: () => ui('此登录方式未启用。', 'This sign-in method is not enabled.'),
  expired: () => ui('登录链接已失效，请重新获取。', 'This link expired. Request a new link.'),
  denied: () => ui('授权已取消。', 'Authorization cancelled.'),
  weak: () => ui('密码不符合要求，至少使用 8 个字符。', 'Use a password with at least 8 characters.'),
  rateLimited: () => ui('请求过于频繁，请稍后再试。', 'Too many requests. Try again later.'),
  existing: () => ui('邮箱可能已注册，请登录或重置密码。', 'Email may be registered. Sign in or reset your password.'),
  samePassword: () => ui('新密码不能与原密码相同。', 'Choose a different password.'),
  network: () => ui('认证服务连接失败，请重试。', 'Authentication connection failed. Try again.'),
  failed: () => ui('认证失败，请重试。', 'Authentication failed. Try again.'),
  verifierHint: () => ui('请在发起登录的同一浏览器中打开邮件里的链接。', 'Open the email link in the same browser where you started signing in.'),
  resend: () => ui('重新获取链接', 'Request a new link'),
  bypass: () => ui('本地预览', 'Local preview'),
  returnDesk: () => ui('返回工作台', 'Back to workspace'),
} as const;

export function authText(key: keyof typeof COPY): string {
  return COPY[key]();
}

export function isVerifierError(error: unknown): boolean {
  const value = error as { code?: string; message?: string; name?: string } | null;
  return /code_verifier|verifier|pkce/i.test(`${value?.code || ''} ${value?.message || ''} ${value?.name || ''}`);
}

export function friendlyAuthError(error: unknown): string {
  const value = error as { code?: string; message?: string; name?: string } | null;
  const code = value?.code || '';
  const message = value?.message || '';
  if (code === 'access_denied') return authText('denied');
  if (/invalid_credentials/.test(code) || /invalid login credentials/i.test(message)) return authText('invalid');
  if (/email_not_confirmed/.test(code)) return authText('unconfirmed');
  if (/provider_disabled|signup_disabled|email_provider_disabled/.test(code) || /disabled|not enabled/i.test(message)) return authText('disabled');
  if (/flow_state|code_verifier|otp_expired|pkce/.test(code) || /verifier|expired|invalid.*code/i.test(message)) return authText('expired');
  if (/weak_password/.test(code)) return authText('weak');
  if (/same_password/.test(code)) return authText('samePassword');
  if (/rate_limit|over_.*limit/.test(code)) return authText('rateLimited');
  if (/already_exists|email_exists/.test(code)) return authText('existing');
  if (/fetch|network|timeout|abort/i.test(`${message} ${value?.name || ''}`)) return authText('network');
  return authText('failed');
}

export function safeAuthReturn(value?: string | null): string {
  if (!value || !value.startsWith('/') || value.startsWith('//') || /[\\\u0000-\u001f]/.test(value)) return '/';
  try {
    const current = new URL(window.location.href);
    const url = new URL(value, current);
    if (url.protocol !== current.protocol || url.host !== current.host || /^\/(?:login|auth\/callback)(?:\/|$)/.test(url.pathname)) return '/';
    return `${url.pathname}${url.search}${url.hash}`;
  } catch { return '/'; }
}

// Raw Storage calls on purpose: a blocked sessionStorage throws to the sign-in flow exactly as before the registry.
export function rememberAuthReturn(value?: string | null): void {
  storageArea(KEYS.authReturn.area).setItem(physicalKey(KEYS.authReturn), safeAuthReturn(value));
}

export function authReturnTo(): string {
  const path = safeAuthReturn(storageArea(KEYS.authReturn.area).getItem(physicalKey(KEYS.authReturn)));
  storageArea(KEYS.authReturn.area).removeItem(physicalKey(KEYS.authReturn));
  return path;
}

export function oauthRedirectTo(recovery = false): string {
  const native = Capacitor.isNativePlatform();
  return `${native ? 'priceaction://auth-callback' : `${window.location.origin}/auth/callback`}${recovery ? '?recovery=1' : ''}`;
}

export function isNativeAuthCallback(href: string): boolean {
  try {
    const url = new URL(href);
    return url.protocol === 'priceaction:' && url.hostname === 'auth-callback' &&
      !url.username && !url.password && !url.port && (url.pathname === '' || url.pathname === '/');
  } catch { return false; }
}

export async function signInWithProvider(provider: 'google' | 'apple'): Promise<void> {
  if (!supabase) throw new Error(authText('unavailable'));
  const native = Capacitor.isNativePlatform();
  const result = await supabase.auth.signInWithOAuth({
    provider,
    options: { redirectTo: oauthRedirectTo(), skipBrowserRedirect: native },
  });
  if (result.error) throw result.error;
  if (native) {
    if (!result.data.url) throw new Error('Missing authorization URL');
    const url = new URL(result.data.url);
    if (url.protocol !== 'https:' || url.username || url.password) throw new Error('Invalid authorization URL');
    const { Browser } = await import('@capacitor/browser');
    await Browser.open({ url: url.href });
  }
}

// auth-js keeps the stored session when a sign-out call fails (anything but 401/403/404), and even the local scope
// calls the server first. So: global, then local, then a teardown that needs no server. Never throws.
// `localOnly` skips the global step: a session our API rejected should not end the person's other devices.
export async function signOut(auth: Pick<GoTrueClient, 'signOut' | 'stopAutoRefresh'>, localOnly = false): Promise<void> {
  try {
    if (!localOnly && !(await auth.signOut()).error) return;
    if (!(await auth.signOut({ scope: 'local' })).error) return;
  } catch { /* A thrown call falls through to the teardown like a returned error. */ }
  await Promise.resolve().then(() => auth.stopAutoRefresh()).catch(() => {});
  removeAuthSession((auth as unknown as { storageKey: string }).storageKey);
}

export interface AuthCallbackResult { session: Session; recovery: boolean; next: string }
const exchanges = new Map<string, Promise<AuthCallbackResult>>();

// StrictMode remounts and the native URL listener can observe the same code.
// Reuse its exchange promise instead of spending a one-time code twice.
export function completeAuthCallback(href = window.location.href): Promise<AuthCallbackResult> {
  const url = new URL(href);
  const current = new URL(window.location.href);
  if (!isNativeAuthCallback(href) && (url.protocol !== current.protocol || url.host !== current.host || url.pathname !== '/auth/callback')) {
    return Promise.reject(new Error('Invalid authentication callback'));
  }
  const key = url.searchParams.get('code') || href;
  if (exchanges.has(key)) return exchanges.get(key)!;
  const request = (async () => {
    if (!supabase) throw new Error(authText('unavailable'));
    const hash = new URLSearchParams(url.hash.slice(1));
    if (url.searchParams.get('error') || hash.has('error')) {
      throw Object.assign(new Error('Authorization failed'), { code: url.searchParams.get('error_code') || hash.get('error_code') || 'access_denied' });
    }
    // Previously issued implicit links need a fresh PKCE email; do not accept
    // bearer tokens supplied in a URL as an alternative to the code exchange.
    if (hash.has('access_token')) throw Object.assign(new Error('Expired link'), { code: 'otp_expired' });
    let recovery = url.searchParams.get('recovery') === '1';
    const { data: { subscription } } = supabase.auth.onAuthStateChange((event) => {
      if (event === 'PASSWORD_RECOVERY') recovery = true;
    });
    try {
      const code = url.searchParams.get('code');
      if (isNativeAuthCallback(href) && !code) throw Object.assign(new Error('Missing authorization code'), { code: 'otp_expired' });
      const result = code ? await supabase.auth.exchangeCodeForSession(code) : await supabase.auth.getSession();
      if (result.error) throw result.error;
      if (!result.data.session) throw Object.assign(new Error('Expired link'), { code: 'otp_expired' });
      return { session: result.data.session, recovery, next: authReturnTo() };
    } finally { subscription.unsubscribe(); }
  })();
  if (exchanges.size >= 8) exchanges.delete(exchanges.keys().next().value!);
  exchanges.set(key, request);
  return request;
}
