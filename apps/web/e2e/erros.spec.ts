import { expect, test } from "@playwright/test";
import { entregar, envelopeDeTexto } from "./canal";
import { sessaoDeAdmin } from "./usuario";

/**
 * A barreira de erro (#212): o que a pessoa vê quando a tela **quebra**, e quando o endereço não
 * existe.
 *
 * Sem ela, quem apareceria é a tela de desenvolvedor do React Router — em inglês, com pilha, e sem
 * dizer o que fazer —, e a casca (cabeçalho e menu) iria junto com a tela quebrada.
 */

test("o endereço que não existe mostra a nossa tela, dentro da casca", async ({ page }) => {
  await sessaoDeAdmin(page, "admin-rota-errada@escola.test");

  await page.goto("/caminho-que-nao-existe");

  await expect(page.getByRole("heading", { name: "Página não encontrada" })).toBeVisible();
  await expect(page.getByRole("status").filter({ hasText: "Esta página não existe" })).toBeVisible();
  // A casca continua de pé: o menu está lá, e a volta é um clique.
  await expect(page.getByRole("navigation", { name: "Área autenticada" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Voltar para a fila" })).toBeVisible();
});

test("a tela que quebra mostra o nosso erro, e não a tela do React Router", async ({ page, request }) => {
  const telefone = "+5511900000031";
  await entregar(
    request,
    envelopeDeTexto({
      telefone,
      nome: "Rita Alves",
      wamid: "wamid.erro.1",
      texto: "Oi! Tudo bem?",
      quando: new Date(Date.now() - 3 * 60_000),
    }),
  );

  await sessaoDeAdmin(page, "admin-tela-quebrada@escola.test");
  await page.getByRole("link", { name: "Rita Alves" }).click();

  // Um corpo que o contrato **não permite** — o contato vem nulo — é a violação de contrato que a
  // barreira existe para pegar. O que ela não pode fazer é mostrar a pilha de quem programa.
  await page.route("**/api/v1/conversas/*", (rota) =>
    rota.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ id: "x", estado: "humano", contato: null }),
    }),
  );
  await page.reload();

  await expect(page.getByRole("heading", { name: "Algo deu errado" })).toBeVisible();
  await expect(page.getByRole("status").filter({ hasText: "Esta tela não carregou" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Recarregar a página" })).toBeVisible();
  // A casca continua de pé — é o que a barreira **dentro** da casca compra.
  await expect(page.getByRole("navigation", { name: "Área autenticada" })).toBeVisible();
});
