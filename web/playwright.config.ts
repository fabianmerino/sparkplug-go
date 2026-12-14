import { defineConfig, devices } from "@playwright/test";

// End-to-end tests run against a live stack: a Primary Host with the console
// embedded (make build-web build-host), a broker, an Edge Node and the Modbus
// simulator from test/simulators. test/e2e/stack.sh starts it.
export default defineConfig({
  testDir: "e2e",
  fullyParallel: false,
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }]] : "list",
  use: {
    baseURL: process.env.E2E_BASE_URL ?? "http://localhost:8080",
    locale: "es-ES",
    trace: "off",
    screenshot: "only-on-failure",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
