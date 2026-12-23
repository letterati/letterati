import { defineConfig, devices } from "@playwright/test"

const port = 57880

// The real core with the built Web UI in it, so its security policy applies.
export default defineConfig({
  testDir: "e2e",
  outputDir: "test-results",
  forbidOnly: !!process.env.CI,
  reporter: "list",
  use: { baseURL: `http://127.0.0.1:${port}`, trace: "retain-on-failure", actionTimeout: 5_000 },
  projects: [
    { name: "desktop", use: { ...devices["Desktop Chrome"] } },
    { name: "phone", use: { ...devices["Pixel 7"] } },
  ],
  webServer: {
    command: `../bin/letterati serve -listen 127.0.0.1:${port} -database-url "$LETTERATI_E2E_DATABASE_URL"`,
    url: `http://127.0.0.1:${port}/healthz`,
  },
})
