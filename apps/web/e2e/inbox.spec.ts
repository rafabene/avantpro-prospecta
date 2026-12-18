import { expect, test } from "@playwright/test";

/**
 * Este teste é o contrato mínimo do harness: tela, API e banco de pé, na mesma execução.
 * Se qualquer peça faltar, ele falha — ao contrário do smoke anterior, que passava com a
 * API desligada.
 */
test("a tela carrega e a API responde pronta", async ({ page }) => {
  await page.goto("/");

  await expect(page.getByRole("heading", { name: "Prospecta" })).toBeVisible();

  // A API sobe antes do banco aceitar conexão (ADR-022), então a primeira consulta pode
  // responder 503. Recarrega até o processo e o banco estarem quentes, em vez de mascarar
  // com espera fixa.
  await expect(async () => {
    await page.reload();
    await expect(page.getByText("pronta")).toBeVisible();
  }).toPass({ timeout: 30_000 });
});
