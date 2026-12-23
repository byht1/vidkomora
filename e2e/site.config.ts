import { defineConfig } from "@playwright/test";

// The landing page: npx playwright test -c site.config.ts
export default defineConfig({
  testDir: ".",
  testMatch: "site.ts",
  use: { baseURL: "http://127.0.0.1:18081/vidkomora/", trace: "off" },
  webServer: { command: "node site-server.mjs", url: "http://127.0.0.1:18081/vidkomora/", reuseExistingServer: false },
});
