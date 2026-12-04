import { useState } from "react";
import { supabase } from "../../../lib/supabase";
import { friendlyAuthError, oauthRedirectTo } from "../../../lib/auth";

export function useAccountActions(text: (zh: string, en: string) => string, userEmail?: string, onSignOut?: () => void | Promise<void>) {
  const [signingOut, setSigningOut] = useState(false);
  const [signOutError, setSignOutError] = useState("");
  const [resetState, setResetState] = useState<{ ok: boolean; message: string } | null>(null);

  async function handleSignOut() {
    setSigningOut(true);
    setSignOutError("");
    try {
      await onSignOut?.();
    } catch (error) {
      setSignOutError(
        error instanceof Error && error.message
          ? error.message
          : text("退出登录失败，请重试。", "Sign-out failed. Try again."),
      );
      setSigningOut(false);
    }
  }
  async function handleChangePassword() {
    if (!supabase || !userEmail) return;
    setResetState(null);
    try {
      const result = await supabase.auth.resetPasswordForEmail(userEmail, {
        redirectTo: oauthRedirectTo(true),
      });
      if (result.error) throw result.error;
      setResetState({
        ok: true,
        message: text(
          `重置邮件已发送至 ${userEmail}，请查收。`,
          `A reset email was sent to ${userEmail}. Check your inbox.`,
        ),
      });
    } catch (error) {
      setResetState({ ok: false, message: friendlyAuthError(error) });
    }
  }

  return { signingOut, signOutError, resetState, handleSignOut, handleChangePassword };
}

export type AccountActions = ReturnType<typeof useAccountActions>;
