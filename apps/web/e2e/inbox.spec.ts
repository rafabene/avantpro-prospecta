import { test, expect } from "@playwright/test";

test("a tela carrega e mostra o cabeçalho", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Prospecta" })).toBeVisible();
});
