import { defineConfig } from "vitest/config";

// Teste de unidade: só src/. e2e/ é do Playwright e não roda no vitest.
export default defineConfig({
  test: {
    include: ["src/**/*.test.ts"],
    environment: "node",
  },
});
