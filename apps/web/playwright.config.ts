import { defineConfig } from "@playwright/test";

const CI = Boolean(process.env.CI);

/**
 * A stack do e2e é o que está em produção: front, API e Postgres. O `globalSetup` recria o
 * banco e aplica migrações antes de qualquer teste; sem isso o e2e passaria com metade da
 * stack desligada, que é pior que não ter e2e.
 */
export default defineConfig({
  testDir: "./e2e",
  globalSetup: "./e2e/global-setup.ts",
  globalTeardown: "./e2e/global-teardown.ts",
  timeout: 30_000,
  expect: { timeout: 10_000 },
  retries: CI ? 1 : 0,
  reporter: CI ? [["list"], ["html", { open: "never" }]] : "list",
  use: {
    baseURL: "http://localhost:5173",
    trace: "on-first-retry",
    screenshot: "only-on-failure",
    video: "retain-on-failure",
  },
  webServer: [
    {
      // API sobe sem banco (ADR-022): /health/live responde mesmo antes do Postgres aceitar
      // conexão, então o e2e não depende da ordem de inicialização.
      command: "cd ../../apps/api && go run ./cmd/api",
      url: "http://localhost:8080/health/live",
      reuseExistingServer: !CI,
      timeout: 90_000,
    },
    {
      command: "npm run dev",
      url: "http://localhost:5173",
      reuseExistingServer: !CI,
      timeout: 90_000,
    },
  ],
});
