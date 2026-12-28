import { expect, test, type Page } from "@playwright/test";
import { chamarComASessao, sessaoDeAdmin } from "./usuario";

/**
 * O estado **vazio** da fila: ninguém esperando.
 *
 * Ele é o único caso que precisa do banco sem ninguém criando conversa, e roda num projeto que
 * espera os outros terminarem (`playwright.config.ts`): em paralelo, uma conversa na posse de
 * outro teste responderia `409` no meio do esvaziamento, e a fila nunca chegaria a ficar vazia.
 */

/** idsDaFila lê a fila pela API, com a sessão da página, como a tela a lê. */
async function idsDaFila(page: Page): Promise<string[]> {
  const { status, corpo } = await chamarComASessao(page, "GET", "/api/v1/conversas?per_page=100");
  expect(status, JSON.stringify(corpo)).toBe(200);
  const pagina = corpo as { data: { id: string }[] };
  return pagina.data.map((conversa) => conversa.id);
}

test("a fila vazia diz que não há ninguém esperando", async ({ page }) => {
  await sessaoDeAdmin(page, "admin-fila-vazia@escola.test");

  // A fila é esvaziada **pela porta da frente**: assumir e encerrar cada conversa que ainda está
  // aberta. É o que o atendente faz, e é o que faz o vazio ser um estado de verdade — e não um
  // banco que ninguém usou.
  const abertas = await idsDaFila(page);
  expect(abertas.length, "os outros casos deixam conversas abertas: sem elas, o vazio provaria nada").toBeGreaterThan(0);
  for (const id of abertas) {
    const assumir = await chamarComASessao(page, "POST", `/api/v1/conversas/${id}/assumir`);
    expect(assumir.status, `assumir ${id}: ${JSON.stringify(assumir.corpo)}`).toBe(200);
    const encerrar = await chamarComASessao(page, "POST", `/api/v1/conversas/${id}/encerrar`);
    expect(encerrar.status, `encerrar ${id}: ${JSON.stringify(encerrar.corpo)}`).toBe(200);
  }
  await page.reload();

  // O vazio diz o que está vazio e o que fazer: silêncio na tela é o que faz o atendente recarregar
  // a página para saber se ela está vazia ou quebrada.
  await expect(page.getByRole("status").filter({ hasText: "Ninguém esperando na fila." })).toBeVisible();
  await expect(page.getByRole("button", { name: "Atualizar" })).toBeVisible();
  await expect(page.getByRole("table")).toHaveCount(0);
});
