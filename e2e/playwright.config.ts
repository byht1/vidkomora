import { join } from "node:path";
import { defineConfig } from "@playwright/test";

process.env.E2E_LOG ??= join(import.meta.dirname, "server.log");

export default defineConfig({
  testDir: ".",
  timeout: 60_000,
  expect: { timeout: 20_000 }, // jobs start real processes, and CI machines are slow
  workers: 1, // one server, one story
  reporter: process.env.CI ? [["github"], ["list"]] : "list",
  use: { actionTimeout: 10_000, baseURL: "http://127.0.0.1:18080/downloader/", locale: "uk-UA", trace: "retain-on-failure", viewport: { width: 1200, height: 900 } },
  webServer: { command: "node server.mjs", url: "http://127.0.0.1:18080/healthz", timeout: 120_000, reuseExistingServer: false },
});
