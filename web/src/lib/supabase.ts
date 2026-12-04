import { fetchWithAuth } from "./apiOrigin";
/// <reference types="vite/client" />
import { AuthClient } from "@supabase/auth-js";
import type { GoTrueClient } from "@supabase/auth-js";
import { PostgrestClient } from "@supabase/postgrest-js";

// The app uses Supabase auth and five PostgREST calls only, so it skips supabase-js (storage, realtime, functions).
export interface SupabaseClient {
  auth: GoTrueClient;
  from: PostgrestClient["from"];
}
// Same defaults supabase-js applies, including the storage key, so sessions stored by earlier builds stay valid.
const storageKeyFor = (url: string) =>
  `sb-${new URL(url).hostname.split(".")[0]}-auth-token`;
export function createClient(url: string, key: string, storageKey = storageKeyFor(url)): SupabaseClient {
  const base = new URL(url);
  const auth = new AuthClient({
    url: new URL("auth/v1", base).href,
    headers: { Authorization: `Bearer ${key}`, apikey: key },
    storageKey,
    autoRefreshToken: true,
    persistSession: true,
    detectSessionInUrl: false,
    flowType: "pkce",
  });
  const rest = new PostgrestClient(new URL("rest/v1", base).href, {
    schema: "public",
    fetch: async (input, init) => {
      const { data } = await auth.getSession();
      const headers = new Headers(init?.headers);
      if (!headers.has("apikey")) headers.set("apikey", key);
      if (!headers.has("Authorization"))
        headers.set("Authorization", `Bearer ${data.session?.access_token ?? key}`);
      return fetch(input, { ...init, headers });
    },
  });
  return { auth, from: (relation) => rest.from(relation) };
}

interface AuthProviders {
  google: boolean;
  apple: boolean;
  email: boolean;
}
interface PublicAuthConfiguration {
  configured: boolean;
  url?: string | null;
  publishableKey?: string | null;
  providers?: AuthProviders;
  reason?: string;
}
export interface AuthConfiguration {
  configured: boolean;
  providers: AuthProviders;
  source: "runtime" | "build" | "none";
  reason?: string;
}
const NO_PROVIDERS: AuthProviders = {
  google: false,
  apple: false,
  email: false,
};
export let supabase: SupabaseClient | null = null;
export let supabaseEnabled = false;
export let authConfiguration: AuthConfiguration = {
  configured: false,
  providers: NO_PROVIDERS,
  source: "none",
  reason: "missing_configuration",
};
let initialization: Promise<void> | null = null;
let activeProject = "";
// The App and the login page re-render on this when a late /api/config answer changes the client or the providers.
const publish = () => window.dispatchEvent(new Event("kairo:auth-config"));

// The build-time project is public by design; it keeps a signed-in user signed in while /api/config is slow or down.
const buildUrl = import.meta.env.VITE_SUPABASE_URL;
const buildKey = import.meta.env.VITE_SUPABASE_ANON_KEY;
const BUILD_WAIT_MS = 1500;
const RETRY_DELAYS_MS = [2000, 5000, 15000];

function publicConfiguration(
  url: unknown,
  key: unknown,
): { url: string; key: string } | null {
  if (
    typeof url !== "string" ||
    typeof key !== "string" ||
    !url.trim() ||
    !key.trim()
  )
    return null;
  try {
    const parsed = new URL(url.trim());
    const loopback = ["localhost", "127.0.0.1", "[::1]"].includes(
      parsed.hostname,
    );
    if (
      (parsed.protocol !== "https:" &&
        !(import.meta.env.DEV && parsed.protocol === "http:" && loopback)) ||
      parsed.username ||
      parsed.password ||
      parsed.search ||
      parsed.hash ||
      parsed.pathname !== "/"
    )
      return null;
    const publicKey = key.trim();
    if (!/^sb_publishable_[A-Za-z0-9_-]+$/.test(publicKey)) {
      const parts = publicKey.split(".");
      if (
        parts.length !== 3 ||
        parts.some((part) => !/^[A-Za-z0-9_-]+$/.test(part))
      )
        return null;
      const payload = JSON.parse(
        atob(parts[1].replace(/-/g, "+").replace(/_/g, "/")),
      );
      if (payload.role !== "anon") return null;
    }
    return { url: parsed.origin, key: publicKey };
  } catch {
    return null;
  }
}
function reject(reason: string) {
  // A client that already exists stays (a signed-in user must keep a way to sign out); only the reason is recorded.
  if (supabase) {
    authConfiguration = { ...authConfiguration, reason };
    return;
  }
  supabase = null;
  supabaseEnabled = false;
  activeProject = "";
  authConfiguration = {
    configured: false,
    providers: NO_PROVIDERS,
    source: "none",
    reason,
  };
}
function enable(
  configuration: { url: string; key: string },
  providers: AuthProviders,
  source: "runtime" | "build",
): boolean {
  try {
    const project = `${configuration.url} ${configuration.key}`;
    // The same project keeps its client (and the listeners attached to it); only the provider toggles change.
    if (!supabase || project !== activeProject) {
      const previous = supabase;
      // Hosts sharing a first label (auth.a.example, auth.b.example) would share the storage key and its broadcast channel,
      // so a switched-to project gets the full host name and never sees the old project's session, here or in another tab.
      const oldUrl = activeProject.split(" ")[0];
      const collides =
        previous && oldUrl !== configuration.url && storageKeyFor(oldUrl) === storageKeyFor(configuration.url);
      supabase = createClient(
        configuration.url,
        configuration.key,
        collides ? `sb-${new URL(configuration.url).hostname}-auth-token` : undefined,
      );
      // The old client's auto-refresh timer, visibility listener and broadcast channel would otherwise outlive it.
      void previous?.auth.dispose();
      activeProject = project;
    }
    supabaseEnabled = true;
    authConfiguration = { configured: true, providers, source };
    return true;
  } catch {
    reject("invalid_public_configuration");
    return false;
  }
}
function enableBuild(configuration: { url: string; key: string }) {
  enable(
    configuration,
    {
      google: import.meta.env.VITE_GOOGLE_AUTH_ENABLED !== "false",
      apple: import.meta.env.VITE_APPLE_AUTH_ENABLED === "true",
      email: true,
    },
    "build",
  );
}

interface RuntimeRead {
  auth?: PublicAuthConfiguration;
  failed: boolean;
  malformed: boolean;
}
async function readRuntime(): Promise<RuntimeRead> {
  const controller = new AbortController();
  const timeout = window.setTimeout(() => controller.abort(), 5000);
  try {
    const response = await fetchWithAuth(
      "/api/config",
      {
        cache: "no-store",
        signal: controller.signal,
        headers: { Accept: "application/json" },
      },
      false,
    );
    if (!response.ok) throw new Error("Public configuration unavailable");
    const data = await response.json();
    if (data?.auth === undefined) return { failed: false, malformed: false };
    if (
      !data.auth ||
      typeof data.auth !== "object" ||
      typeof data.auth.configured !== "boolean"
    )
      return { failed: false, malformed: true };
    return { auth: data.auth, failed: false, malformed: false };
  } catch {
    return { failed: true, malformed: false };
  } finally {
    window.clearTimeout(timeout);
  }
}

// Runtime configuration wins over the build one; an invalid runtime answer never falls back to the build project.
function apply({ auth: runtime, failed, malformed }: RuntimeRead) {
  if (malformed) return reject("invalid_public_configuration");
  if (runtime?.configured) {
    const configuration = publicConfiguration(
      runtime.url,
      runtime.publishableKey,
    );
    const providers = runtime.providers;
    if (
      !configuration ||
      !providers ||
      ["google", "apple", "email"].some(
        (key) => typeof providers[key as keyof AuthProviders] !== "boolean",
      )
    )
      return reject("invalid_public_configuration");
    enable(
      configuration,
      {
        google: providers.google,
        apple: providers.apple,
        email: providers.email,
      },
      "runtime",
    );
    return;
  }
  if (runtime?.reason === "invalid_public_configuration")
    return reject(runtime.reason);
  const build = publicConfiguration(buildUrl, buildKey);
  if (build) return enableBuild(build);
  reject(
    buildUrl || buildKey
      ? "invalid_public_configuration"
      : runtime?.reason ||
          (failed ? "configuration_unavailable" : "missing_configuration"),
  );
}

// A failed read is retried in the background (2 s, 5 s, 15 s); the first answer, even `configured: false`, ends it.
function retry(index = 0) {
  if (index >= RETRY_DELAYS_MS.length) return;
  window.setTimeout(async () => {
    const result = await readRuntime();
    apply(result);
    publish();
    if (result.failed) retry(index + 1);
  }, RETRY_DELAYS_MS[index]);
}

async function bootstrap(): Promise<void> {
  const build = publicConfiguration(buildUrl, buildKey);
  const first = readRuntime();
  if (!build) {
    const result = await first;
    apply(result);
    if (result.failed) retry();
    return;
  }
  const early = await Promise.race([
    first,
    new Promise<null>((resolve) => window.setTimeout(resolve, BUILD_WAIT_MS, null)),
  ]);
  if (early) {
    apply(early);
    if (early.failed) retry();
    return;
  }
  enableBuild(build);
  void first.then((result) => {
    apply(result);
    publish();
    if (result.failed) retry();
  });
}

export function initializeSupabase(): Promise<void> {
  initialization ??= bootstrap();
  return initialization;
}
