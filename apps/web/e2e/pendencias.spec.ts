import { expect, test } from "@playwright/test";
import { entregar, envelopeDeTexto } from "./canal";
import {
  SENHA_DEFINITIVA,
  criarUsuarioDeOperacao,
  entrar,
  expectSenhaAtualizada,
  preencherTroca,
  sessaoDeAdmin,
  trocarSenha,
} from "./usuario";

/**
 * A tela de Pendências (F0.7): o que o sistema espera de alguém.
 *
 * A aparição é **determinística** sem tocar em nada global: a ingestão usa o `timestamp` da
 * mensagem do contato como início da espera, e a espera **útil** acumula ao longo dos dias (cada
 * trecho aberto soma). Uma conversa entregue com uma semana de atraso carrega o expediente de
 * vários dias — muito acima dos 20 min do SLA —, e a pendência aparece **independentemente do
 * relógio**: madrugada, domingo ou feriado. É a própria porta do provedor que envelhece a conversa
 * do teste, sem `psql` e sem mexer na tabela de horário (que é compartilhada pelos 4 workers).
 */

/** umaSemanaAtras é o `timestamp` que envelhece só a conversa deste teste. */
function umaSemanaAtras(): Date {
  return new Date(Date.now() - 7 * 24 * 60 * 60_000);
}

test("a pendência aparece, leva à conversa e some ao assumir", async ({ page, request }) => {
  const telefone = "+5511900000071";
  const nome = "Helena Dias";
  // O contato escreveu uma semana atrás: a conversa nasce na fila com `aguardando_desde` naquele
  // instante, e a espera útil somada desde então estoura o SLA de 20 min em qualquer dia da semana.
  await entregar(
    request,
    envelopeDeTexto({
      telefone,
      nome,
      wamid: "wamid.pend.1",
      texto: "Oi! Ainda tem vaga?",
      quando: umaSemanaAtras(),
    }),
  );

  await sessaoDeAdmin(page, "admin-pendencias@escola.test");

  // O menu do admin tem a tela, e é por ele que se entra.
  const menu = page.getByRole("navigation", { name: "Área autenticada" });
  await expect(menu.getByRole("link", { name: "Pendências" })).toHaveCount(1);
  await menu.getByRole("link", { name: "Pendências" }).click();
  await expect(page.getByRole("heading", { name: "Pendências" })).toBeVisible();

  // A lista agrupa por tipo, e o item diz o que fazer — o texto vem do servidor (`o_que_fazer`).
  await expect(page.getByRole("heading", { name: "SLA estourando" })).toBeVisible();
  const item = page.getByRole("link", { name: nome });
  await expect(item).toBeVisible();
  await expect(item).toContainText("Assumir a conversa");

  // Cada item leva à conversa que resolve.
  await item.click();
  await expect(page.getByRole("heading", { name: nome })).toBeVisible();
  expect(page.url()).toMatch(/\/conversas\/[0-9a-f-]{36}$/);

  // Assumir **resolve** a condição, e a pendência sai da lista sozinha — sem fechar nada.
  await page.getByRole("button", { name: "Assumir conversa" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Você assumiu a conversa." })).toBeVisible();

  await menu.getByRole("link", { name: "Pendências" }).click();
  await expect(page.getByRole("heading", { name: "Pendências" })).toBeVisible();
  await expect(page.getByRole("link", { name: nome })).toHaveCount(0);
});

test("a professora não alcança as pendências, e o item não aparece no menu", async ({ page }) => {
  const email = "professora-sem-pendencias@escola.test";
  const temporaria = criarUsuarioDeOperacao(email, "professora");
  await entrar(page, email, temporaria);
  await preencherTroca(page, temporaria, SENHA_DEFINITIVA);
  await trocarSenha(page);
  await expectSenhaAtualizada(page);

  // A UI esconde o que já é proibido (ADR-018): o item não aparece para quem não atende.
  const menu = page.getByRole("navigation", { name: "Área autenticada" });
  await expect(menu.getByRole("link", { name: "Pendências" })).toHaveCount(0);

  // Forçar a rota explica o papel necessário, e o que a pessoa vê **não é erro**: é o papel fazendo
  // o seu trabalho — erro seria culpar quem não fez nada de errado.
  await page.goto("/pendencias");
  await expect(page.getByRole("heading", { name: "Pendências" })).toBeVisible();
  await expect(page.getByRole("status").filter({ hasText: "A sua conta não alcança" })).toBeVisible();
});
