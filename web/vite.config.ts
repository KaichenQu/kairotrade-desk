import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import path from "node:path";
import { readdirSync } from "node:fs";

const apiProxy = process.env.KAIRO_API_PROXY || "http://127.0.0.1:3000";
const appSha = process.env.VERCEL_GIT_COMMIT_SHA || process.env.GITHUB_SHA || "dev";

function publicLogoFiles(directory: string) {
  try {
    return readdirSync(path.resolve(__dirname, "public", directory));
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return [];
    throw error;
  }
}

// Lets an operator read which commit a deployment serves at /version.json.
const versionMarker = {
  name: "kairo-version-marker",
  generateBundle() {
    this.emitFile({
      type: "asset",
      fileName: "version.json",
      source: JSON.stringify({ sha: appSha, builtAt: new Date().toISOString() }),
    });
  },
};

export default defineConfig({
  plugins: [react(), tailwindcss(), versionMarker],
  define: {
    __APP_SHA__: JSON.stringify(appSha),
    __COMPANY_LOGO_FILES__: JSON.stringify(publicLogoFiles("companies")),
    __BRAND_LOGO_FILES__: JSON.stringify(publicLogoFiles("brands")),
  },
  // Native artifacts use only explicit public build settings, never local env files.
  envDir: process.env.KAIRO_NATIVE_BUILD === "1" ? false : undefined,
  resolve: {
    alias: { "@": path.resolve(__dirname, "src") },
  },
  build: {
    sourcemap: false,
    outDir: "dist",
    emptyOutDir: true,
    rollupOptions: {
      output: {
        onlyExplicitManualChunks: true,
        manualChunks(id) {
          // The one file allowed to spell personal-API vendors gets its own chunk, so the bundle check can scope that exception.
          if (id.endsWith("/src/features/settings/modelPresets.ts")) return "model-presets";
          if (!id.includes("/node_modules/")) return;
          if (
            /\/node_modules\/(react|react-dom|scheduler|react-router|react-router-dom|use-sync-external-store)\//.test(
              id,
            )
          )
            return "vendor-react";
          if (
            /\/node_modules\/(@radix-ui\/|@floating-ui\/|aria-hidden\/|react-remove-scroll[^/]*\/|react-style-singleton\/|use-callback-ref\/|use-sidecar\/|get-nonce\/)/.test(
              id,
            )
          )
            return "vendor-select";
          if (/\/node_modules\/(lightweight-charts|fancy-canvas)\//.test(id))
            return "vendor-market-chart";
        },
      },
    },
  },
  server: {
    host: "127.0.0.1",
    port: 5174,
    strictPort: true,
    // Native sync rewrites Swift and bundled assets; these are not web source changes.
    watch: { ignored: ["**/ios/**", "**/android/**", "**/capacitor.config.*", "**/scripts/prepare-ios.mjs"] },
    proxy: {
      // changeOrigin required for SSE streams (/api/live uses EventSource).
      // 127.0.0.1 (not localhost): Node may resolve localhost to ::1, which
      // silently proxies to whatever else is bound on the IPv6 loopback.
      // KAIRO_API_PROXY points the dev server at another API, e.g. https://api.example.com; an https
      // target gets its certificate checked.
      "/api": {
        target: apiProxy,
        changeOrigin: true,
        secure: apiProxy.startsWith("https:"),
      },
    },
  },
});
