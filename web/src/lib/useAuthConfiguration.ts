import { useSyncExternalStore } from "react";
import * as authentication from "./supabase";

// Namespace import on purpose: test doubles of ./supabase export only part of its surface.
function subscribe(listener: () => void) {
  window.addEventListener("kairo:auth-config", listener);
  return () => window.removeEventListener("kairo:auth-config", listener);
}

// Re-renders when a late /api/config answer changes the client or the providers.
export function useAuthConfiguration() {
  return useSyncExternalStore(subscribe, () => authentication.authConfiguration);
}
