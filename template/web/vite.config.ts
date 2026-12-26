import preact from "@preact/preset-vite";
import tailwindcss from "@tailwindcss/vite";
import { loadEnv } from "vite";
import { defineConfig } from "vitest/config";

// Far from UTC, so that a test notices a time that is not shown in local time.
if (process.env.VITEST) process.env.TZ = "America/New_York";

export default defineConfig(({ mode }) => {
  // The environment wins over .env, as in the Go app.
  const env = loadEnv(mode, `${import.meta.dirname}/..`, ["PORT", "WEB_PORT"]);
  // The original Host is kept, because the API compares it with the Origin.
  const api = { target: `http://127.0.0.1:${env.PORT || 8080}`, changeOrigin: false };

  return {
    // Without the aliases, a library that needs React fails to build instead of
    // bringing preact/compat along unnoticed.
    plugins: [preact({ reactAliasesEnabled: false }), tailwindcss()],
    server: {
      host: "127.0.0.1",
      port: Number(env.WEB_PORT || 5173),
      strictPort: true,
      proxy: { "/api": api, "/health": api },
    },
    build: {
      assetsInlineLimit: 0, // the Content-Security-Policy refuses data: addresses
    },
    test: {
      // The slowest test takes about a second. On a busy computer it can be many times that,
      // and a test that fails only then helps nobody.
      testTimeout: 20_000,
      environment: "jsdom",
      setupFiles: "src/test/setup.ts",
    },
  };
});
