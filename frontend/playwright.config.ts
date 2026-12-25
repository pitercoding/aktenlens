import { defineConfig, devices } from "@playwright/test";

// End-to-end tests: a real browser against the whole application, already
// running (make dev + make migrate) with the fake AI.
export default defineConfig({
  testDir: "./e2e",
  // The tests share one server and its rate limits: one at a time.
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  forbidOnly: Boolean(process.env.CI),
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }]] : "list",
  use: {
    baseURL: process.env.E2E_BASE_URL ?? "http://localhost:3000",
    // What happened, step by step, kept only when a test fails.
    trace: "retain-on-failure",
  },
  // "chrome" is the Google Chrome already installed: nothing to download.
  projects: [{ name: "chrome", use: { ...devices["Desktop Chrome"], channel: "chrome" } }],
});
