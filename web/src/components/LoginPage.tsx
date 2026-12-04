import { useEffect, useRef, useState } from "react";
import { useLocation } from "react-router-dom";
import { ArrowLeft, Eye, EyeOff } from "lucide-react";
import { Button, buttonVariants } from "./ui/button";
import BrandMark from "./BrandMark";
import ProductLayers from "./ProductLayers";
import PageHeader from "./ui/PageHeader";
import { supabase } from "../lib/supabase";
import * as authentication from "../lib/supabase";
import { useAuthConfiguration } from "../lib/useAuthConfiguration";
import { useMediaQuery } from "../lib/useMediaQuery";
import { getLang, ui, type Lang } from "../i18n";
import {
  authReturnTo,
  authText as a,
  friendlyAuthError,
  oauthRedirectTo,
  rememberAuthReturn,
  signInWithProvider,
} from "../lib/auth";

interface Props {
  onBypass?: () => void;
  onComplete?: (path: string) => void;
  onLanguageChange: (lang: Lang) => void;
}

const APPLE_AUTH_ENABLED = import.meta.env.VITE_APPLE_AUTH_ENABLED === "true";

export default function LoginPage({ onBypass, onComplete, onLanguageChange }: Props) {
  const wide = useMediaQuery("(min-width: 1024px)");
  const [mode, setMode] = useState<"signin" | "create" | "reset">("signin");
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const errorRef = useRef<HTMLParagraphElement>(null);
  const location = useLocation();
  // Fields are disabled while a request runs, which drops focus; move it to the error so it is read and visible.
  useEffect(() => {
    if (error) errorRef.current?.focus();
  }, [error]);
  // A failed native callback sends the reason here through router state.
  useEffect(() => {
    const reason = (location.state as { authError?: string } | null)?.authError;
    if (reason) setError(reason);
  }, [location.state]);
  const configuration = useAuthConfiguration();
  const providers = configuration?.providers || {
    google: true,
    apple: APPLE_AUTH_ENABLED,
    email: true,
  };
  const showEmail = !supabase || providers.email;
  const showGoogle = !supabase || providers.google;
  const configurationError =
    configuration?.reason === "invalid_public_configuration"
      ? ui("登录配置无效", "Invalid sign-in configuration")
      : configuration?.reason === "configuration_unavailable"
        ? ui(
            "登录配置读取失败，请重试。",
            "Unable to load sign-in configuration. Try again.",
          )
        : a("unavailable");
  const prepareReturn = () =>
    rememberAuthReturn(new URLSearchParams(window.location.search).get("next"));
  const complete = () => {
    const path = authReturnTo();
    if (onComplete) onComplete(path);
    else window.location.replace(path);
  };
  const changeMode = (next: typeof mode) => {
    setMode(next);
    setError("");
    setNotice("");
    setPassword("");
  };
  const oauth = async (provider: "google" | "apple") => {
    if (!supabase || loading || !providers[provider]) return;
    setLoading(true);
    setError("");
    setNotice("");
    prepareReturn();
    try {
      await signInWithProvider(provider);
    } catch (err) {
      setError(friendlyAuthError(err));
    } finally {
      setLoading(false);
    }
  };
  const submit = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!supabase || loading || !providers.email) return;
    if (!/^[^\s@]+@[^\s@]+$/.test(email.trim())) {
      setError(a("missingEmail"));
      return;
    }
    setLoading(true);
    setError("");
    setNotice("");
    prepareReturn();
    try {
      if (mode === "reset") {
        const result = await supabase.auth.resetPasswordForEmail(email.trim(), {
          redirectTo: oauthRedirectTo(true),
        });
        if (result.error) throw result.error;
        setNotice(a("resetNotice"));
      } else if (mode === "create") {
        const result = await supabase.auth.signUp({
          email: email.trim(),
          password,
          options: { emailRedirectTo: oauthRedirectTo() },
        });
        if (result.error) throw result.error;
        if (result.data.session) complete();
        else {
          setNotice(a("signupNotice"));
          setPassword("");
        }
      } else {
        const result = await supabase.auth.signInWithPassword({
          email: email.trim(),
          password,
        });
        if (result.error) throw result.error;
        if (!result.data.session) throw new Error("No authentication session");
        complete();
      }
    } catch (err) {
      setError(friendlyAuthError(err));
    } finally {
      setLoading(false);
    }
  };

  const errorLine = (
    <p ref={errorRef} id="auth-error" className="login-error" role="alert" tabIndex={-1}>
      {error}
    </p>
  );
  return (
    <div className="login-page login-page-with-product">
      <section
        className="auth-modal"
        data-mk-spot=""
        aria-labelledby="auth-title"
        aria-busy={loading}
      >
        <span className="ui-card-decoration" aria-hidden="true">
          <span className="ui-card-backplate" data-mk="tilt" data-mk-max="4" data-mk-backplate="" />
        </span>
        <span className="auth-lang-slot">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="auth-lang"
            lang={getLang() === "zh" ? "en" : "zh-CN"}
            onClick={() => onLanguageChange(getLang() === "zh" ? "en" : "zh")}
          >
            {ui("中文", "English", getLang() === "zh" ? "en" : "zh")}
          </Button>
        </span>
        <div className="auth-brand">
          <BrandMark size={38} />
          <b>KairoTrade</b>
        </div>
        <div id="auth-title">
          <PageHeader title={a(mode)} />
        </div>
        {!supabase && (
          <>
            <p className="login-error" role="alert">
              {configurationError}
            </p>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="auth-config-retry"
              onClick={() => window.location.reload()}
            >
              {ui("重新检查", "Check again")}
            </Button>
          </>
        )}
        {supabase && !Object.values(providers).some(Boolean) && (
          <p className="login-error" role="alert">
            {ui("暂无可用登录方式", "No sign-in methods enabled")}
          </p>
        )}
        {mode !== "reset" && (showGoogle || providers.apple) && (
          <>
            <div
              className={`auth-social${showGoogle && providers.apple ? "" : " single"}`}
            >
              {showGoogle && (
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => oauth("google")}
                  disabled={loading || !supabase}
                >
                  <svg
                    width="18"
                    height="18"
                    viewBox="0 0 18 18"
                    aria-hidden="true"
                  >
                    <path
                      fill="#4285F4"
                      d="M17.64 9.2a10.34 10.34 0 0 0-.16-1.84H9v3.48h4.84a4.14 4.14 0 0 1-1.8 2.72v2.26h2.92c1.7-1.57 2.68-3.88 2.68-6.62z"
                    />
                    <path
                      fill="#34A853"
                      d="M9 18c2.43 0 4.47-.8 5.96-2.18l-2.92-2.26a5.45 5.45 0 0 1-8.1-2.87H.79v2.33A9 9 0 0 0 9 18z"
                    />
                    <path
                      fill="#FBBC05"
                      d="M3.94 10.69A5.41 5.41 0 0 1 3.66 9c0-.58.1-1.15.28-1.69V4.98H.79A9 9 0 0 0 0 9c0 1.45.35 2.82.79 4.02l3.15-2.33z"
                    />
                    <path
                      fill="#EA4335"
                      d="M9 3.58c1.32 0 2.51.45 3.44 1.34l2.58-2.58A9 9 0 0 0 9 0 9 9 0 0 0 .79 4.98l3.15 2.33A5.36 5.36 0 0 1 9 3.58z"
                    />
                  </svg>
                  {a("google")}
                </Button>
              )}
              {providers.apple && (
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => oauth("apple")}
                  disabled={loading || !supabase}
                >
                  {a("apple")}
                </Button>
              )}
            </div>
            {showEmail && (
              <div className="divider">
                <span>{a("or")}</span>
              </div>
            )}
          </>
        )}
        {showEmail && (
          <form onSubmit={submit} noValidate>
            <label htmlFor="auth-email">{a("email")}</label>
            <input
              id="auth-email"
              type="email"
              autoComplete="email"
              autoCapitalize="none"
              spellCheck={false}
              required
              disabled={loading || !supabase}
              placeholder="you@example.com"
              value={email}
              onChange={(event) => setEmail(event.target.value)}
              aria-describedby={error ? "auth-error" : undefined}
              aria-invalid={Boolean(error) || undefined}
            />
            {mode !== "reset" && (
              <>
                <label htmlFor="auth-password">{a("password")}</label>
                <div className="password-field">
                  <input
                    id="auth-password"
                    type={showPassword ? "text" : "password"}
                    autoComplete={
                      mode === "signin" ? "current-password" : "new-password"
                    }
                    required
                    minLength={mode === "create" ? 8 : undefined}
                    disabled={loading || !supabase}
                    placeholder={
                      mode === "create" ? a("passwordHint") : undefined
                    }
                    value={password}
                    onChange={(event) => setPassword(event.target.value)}
                    aria-describedby={error ? "auth-error" : undefined}
                    aria-invalid={Boolean(error) || undefined}
                  />
                  <span className="password-toggle" data-overlay-ok>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      aria-label={a(showPassword ? "hide" : "show")}
                      aria-pressed={showPassword}
                      // Pointer presses keep the caret in the password field.
                      onMouseDown={(event) => event.preventDefault()}
                      onClick={() => setShowPassword((value) => !value)}
                      disabled={loading || !supabase}
                    >
                      {showPassword ? <EyeOff size={18} aria-hidden="true" /> : <Eye size={18} aria-hidden="true" />}
                    </Button>
                  </span>
                </div>
              </>
            )}
            {error && errorLine}
            {mode === "signin" && (
              <div className="auth-options">
                <span />
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  disabled={loading}
                  onClick={() => changeMode("reset")}
                >
                  {a("forgot")}
                </Button>
              </div>
            )}
            <Button
              className="auth-submit"
              type="submit"
              disabled={!supabase}
              aria-busy={loading || undefined}
            >
              {loading
                ? a("working")
                : a(mode === "reset" ? "sendReset" : mode)}
            </Button>
          </form>
        )}
        {error && !showEmail && errorLine}
        {notice && (
          <p className="login-notice" role="status">
            {notice}
          </p>
        )}
        {showEmail && (
          <div className="auth-switch">
            {mode === "reset"
              ? ""
              : a(mode === "signin" ? "newAccount" : "existingAccount")}
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={loading}
              onClick={() =>
                changeMode(mode === "signin" ? "create" : "signin")
              }
            >
              {a(mode === "signin" ? "create" : "back")}
            </Button>
          </div>
        )}
        {import.meta.env.DEV && onBypass && (
          <Button type="button" variant="ghost" size="sm" className="login-bypass mx-auto flex w-fit" onClick={onBypass}>
            {a("bypass")}
          </Button>
        )}
        <a className={buttonVariants({ variant: "ghost", size: "sm", className: "auth-return mx-auto flex w-fit" })} href="/">
          <ArrowLeft size={14} aria-hidden="true" />
          {a("returnDesk")}
        </a>
      </section>
      <div className="login-product"><ProductLayers defaultOpen={wide} /></div>
    </div>
  );
}
