import { useEffect, useState } from "react";
import { supabase } from "../../../lib/supabase";

// Signed in or not; null while unknown. The shell passes `authenticated` when it knows; otherwise this asks Supabase
// (same idiom App.tsx uses). The journal API is JWT-gated, so the composer is replaced by the sign-in gate without a session.
export function useJournalAuth(authenticated?: boolean): boolean | null {
  const [authed, setAuthed] = useState<boolean | null>(authenticated ?? null);
  useEffect(() => {
    let active = true;
    if (authenticated !== undefined) {
      setAuthed(authenticated);
      return;
    }
    if (!supabase) {
      setAuthed(false);
      return;
    }
    supabase.auth.getSession().then(({ data: { session } }) => {
      if (active) setAuthed(!!session);
    });
    const {
      data: { subscription },
    } = supabase.auth.onAuthStateChange((_e, session) => {
      if (active) setAuthed(!!session);
    });
    return () => {
      active = false;
      subscription.unsubscribe();
    };
  }, [authenticated]);
  return authed;
}
