import { expect, test, type Page } from "@playwright/test";
import {
  SENHA_DEFINITIVA,
  chamarComASessao,
  criarUsuarioDeOperacao,
  entrar,
  expectSenhaAtualizada,
  preencherTroca,
  sessaoDeAdmin,
  trocarSenha,
} from "./usuario";

/**
 * A tela da política da escola (#228): o horário de atendimento e o SLA.
 *
 * A tela **não recalcula** nada — quem deriva "está aberto?" e o SLA é o servidor. O que o e2e
 * prova: a tela lê a política da migração, o expediente inválido é recusado **com texto** e o banco
 * não fica meio-editado, e mudar o SLA reflete na leitura seguinte sem restart (o servidor lê o
 * dado a cada requisição). O SLA é um valor **compartilhado** pelos 4 trabalhadores: o caso o muda
 * para 30 e o restaura, e 30 min não vira o resultado de nenhum outro caso (as esperas dos demais
 * são de 90 min ou de uma semana).
 */

/** slaDaTela é o campo do SLA, sempre relido do DOM (o locator é preguiçoso). */
function slaDaTela(page: Page) {
  return page.getByLabel("SLA de atendimento (minutos)");
}

test("o expediente inválido é recusado com texto, e o banco não fica meio-editado", async ({ page }) => {
  await sessaoDeAdmin(page, "admin-politica-invalida@escola.test");

  const menu = page.getByRole("navigation", { name: "Área autenticada" });
  await menu.getByRole("link", { name: "Política de atendimento" }).click();
  await expect(page.getByRole("heading", { name: "Política de atendimento" })).toBeVisible();

  // A política da migração: SLA de 20 min e a sexta com uma faixa só (17:00–19:30).
  await expect(slaDaTela(page)).toHaveValue("20");
  // O texto de apoio diz que o prazo só corre no expediente: sem ele, o número vira um prazo de
  // relógio de parede, e a pessoa configura esperando o produto errado.
  await expect(page.getByText(/só corre dentro do horário de atendimento/)).toBeVisible();
  await expect(page.getByLabel("Sexta, início da faixa 1")).toHaveValue("17:00");
  await expect(page.getByLabel("Sexta, fim da faixa 1")).toHaveValue("19:30");

  // Acrescenta uma segunda faixa à sexta que **sobrepõe** a primeira (18:00–20:00 sobre 17:00–19:30).
  const sexta = page.getByRole("group", { name: "Sexta" });
  await sexta.getByRole("button", { name: "Adicionar faixa" }).click();
  await page.getByLabel("Sexta, início da faixa 2").fill("18:00");
  await page.getByLabel("Sexta, fim da faixa 2").fill("20:00");
  await page.getByRole("button", { name: "Salvar" }).click();

  // A recusa chega com texto, colada na faixa.
  await expect(page.getByText("Esta faixa se sobrepõe a outra de sexta.")).toBeVisible();

  // E o banco **não** foi tocado: a sexta continua com uma faixa só. O estado meio-editado — a
  // faixa nova gravada e a antiga removida, ou as duas — não existe.
  const { corpo } = await chamarComASessao(page, "GET", "/api/v1/politica-de-atendimento");
  const daSexta = (corpo as { faixas: { dia_da_semana: number }[] }).faixas.filter((f) => f.dia_da_semana === 5);
  expect(daSexta).toHaveLength(1);
});

test("mudar o SLA reflete na leitura seguinte, sem restart", async ({ page }) => {
  await sessaoDeAdmin(page, "admin-politica-sla@escola.test");

  const menu = page.getByRole("navigation", { name: "Área autenticada" });
  try {
    await menu.getByRole("link", { name: "Política de atendimento" }).click();
    await expect(page.getByRole("heading", { name: "Política de atendimento" })).toBeVisible();
    await expect(slaDaTela(page)).toHaveValue("20");

    await slaDaTela(page).fill("30");
    await page.getByRole("button", { name: "Salvar" }).click();
    await expect(page.getByRole("status").filter({ hasText: "Política de atendimento salva." })).toBeVisible();
    await expect(slaDaTela(page)).toHaveValue("30");

    // Reload prova a persistência; o GET prova que o servidor passou a **ler** o novo valor na hora
    // — é o "sem restart" que a tela promete.
    await page.reload();
    await expect(slaDaTela(page)).toHaveValue("30");
    const lida = await chamarComASessao(page, "GET", "/api/v1/politica-de-atendimento");
    expect((lida.corpo as { sla_minutos: number }).sla_minutos).toBe(30);
  } finally {
    // Restaura o SLA da migração mesmo se o caso falhar: é um valor compartilhado.
    await page.goto("/politica-de-atendimento");
    await slaDaTela(page).fill("20");
    await page.getByRole("button", { name: "Salvar" }).click();
    await expect(page.getByRole("status").filter({ hasText: "Política de atendimento salva." })).toBeVisible();
  }
});

test("a professora não alcança a política, e o item não aparece no menu", async ({ page }) => {
  const email = "professora-sem-politica@escola.test";
  const temporaria = criarUsuarioDeOperacao(email, "professora");
  await entrar(page, email, temporaria);
  await preencherTroca(page, temporaria, SENHA_DEFINITIVA);
  await trocarSenha(page);
  await expectSenhaAtualizada(page);

  // A UI esconde o que já é proibido (ADR-018): a política é configuração do admin.
  const menu = page.getByRole("navigation", { name: "Área autenticada" });
  await expect(menu.getByRole("link", { name: "Política de atendimento" })).toHaveCount(0);

  // Forçar a rota explica o papel necessário — recusa, e não erro.
  await page.goto("/politica-de-atendimento");
  await expect(page.getByRole("heading", { name: "Política de atendimento" })).toBeVisible();
  await expect(page.getByRole("status").filter({ hasText: "A sua conta não alcança" })).toBeVisible();
});
