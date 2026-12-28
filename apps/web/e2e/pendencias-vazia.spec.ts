import { expect, test } from "@playwright/test";
import { sessaoDeAdmin } from "./usuario";

/**
 * O estado **vazio** das pendências: nada esperando ninguém — o estado **bom** da tela (F0.7).
 *
 * Roda depois da suíte e **depois do `fila-vazia`** (`playwright.config.ts`): o `fila-vazia` assume
 * e encerra toda conversa aberta, e é isso que garante que não há pendência derivada quando este
 * caso roda. Sem essa espera, uma conversa que outro caso deixa na fila com uma mensagem de 90 min
 * atrás seria uma pendência **dentro do expediente**, e o vazio viraria corrida com o relógio de
 * parede.
 */
test("sem pendências, a tela diz que é o estado bom", async ({ page }) => {
  await sessaoDeAdmin(page, "admin-pendencias-vazia@escola.test");

  await page.goto("/pendencias");

  await expect(page.getByRole("heading", { name: "Pendências" })).toBeVisible();
  // O vazio diz que é **bom**: nada esperando ninguém é notícia boa, e o texto tem de dizer isso.
  await expect(page.getByRole("status").filter({ hasText: "Nada esperando ninguém" })).toBeVisible();
  await expect(page.getByRole("list")).toHaveCount(0);
});
