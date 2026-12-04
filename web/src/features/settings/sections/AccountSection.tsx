import { LogIn, UserRound } from "lucide-react";
import { Button, buttonVariants } from "../../../components/ui/button";
import { supabase } from "../../../lib/supabase";
import type { AccountActions } from "../hooks/useAccountActions";

export default function AccountSection({ text, userEmail, onSignIn, onSignOut, onClose, actions }: {
  text: (zh: string, en: string) => string;
  userEmail?: string;
  onSignIn?: () => void;
  onSignOut?: () => void | Promise<void>;
  onClose: () => void;
  // Owned by the modal so a pending sign-out or reset message survives switching sections.
  actions: AccountActions;
}) {
  const { signingOut, signOutError, resetState, handleSignOut, handleChangePassword } = actions;
  return (
    <section
      className="settings-section"
      aria-label={text("账户设置", "Account settings")}
    >
      <div className="settings-row settings-identity">
        <span className="settings-identity-mark" aria-hidden="true">
          <UserRound size={22} />
        </span>
        <h3>{userEmail || text("未登录", "Signed out")}</h3>
        {!userEmail && (onSignIn ? (
          <Button type="button" onClick={onSignIn}>
            <LogIn size={15} aria-hidden="true" />
            {text("登录", "Sign in")}
          </Button>
        ) : (
          <a className={buttonVariants()} href="/login" onClick={onClose}>
            <LogIn size={15} aria-hidden="true" />
            {text("登录", "Sign in")}
          </a>
        ))}
      </div>
      {userEmail && onSignOut && (
        <>
          {supabase && (
            <button type="button" className="settings-row settings-row-action" onClick={() => void handleChangePassword()}>
              {text("修改密码", "Change password")}
            </button>
          )}
          <button
            type="button"
            className="settings-row settings-row-action is-danger"
            aria-busy={signingOut || undefined}
            onClick={() => void handleSignOut()}
          >
            {signingOut
              ? text("正在退出…", "Signing out…")
              : text("退出登录", "Sign out")}
          </button>
          {resetState && (
            <p
              className={`settings-test-result ${resetState.ok ? "ok" : "err"}`}
              role={resetState.ok ? "status" : "alert"}
            >
              {resetState.message}
            </p>
          )}
          {signOutError && (
            <p className="settings-test-result err" role="alert">
              {signOutError}
            </p>
          )}
        </>
      )}
    </section>
  );
}
