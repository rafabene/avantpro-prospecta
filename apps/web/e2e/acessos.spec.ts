import { expect, test } from "@playwright/test";

/**
 * O contrato mínimo do harness: tela, API e **banco** de pé, na mesma execução. Se qualquer peça
 * faltar, ele falha — ao contrário do smoke que passava com a API desligada.
 *
 * A prova é a recusa do login: ela exige o processo de pé, o `Origin` aceito e o banco consultado
 * (o e-mail é procurado, não encontrado, e a resposta é igual à de senha errada). A tela do
 * esqueleto saiu com a chegada das telas — o que sobrou para provar o harness é isto.
 */
test("a tela carrega, a guarda manda ao login e a API recusa credencial errada", async ({ page }) => {
  await page.goto("/");

  // Sem sessão, o lugar é o login: a guarda pergunta `/me`, recebe `401` e manda para cá.
  await expect(page.getByRole("heading", { name: "Prospecta" })).toBeVisible();
  await expect(page.getByLabel("E-mail")).toBeVisible();

  // A API sobe antes do banco aceitar conexão (ADR-022), então a primeira tentativa pode falhar
  // por peça fria. Repete até a recusa vir com o corpo certo, em vez de mascarar com espera fixa.
  await expect(async () => {
    await page.getByLabel("E-mail").fill("ninguem@escola.test");
    await page.getByLabel("Senha").fill("senha-de-teste-123");
    await page.getByRole("button", { name: "Entrar" }).click();
    await expect(page.getByRole("alert")).toHaveText("E-mail ou senha inválidos.");
  }).toPass({ timeout: 30_000 });
});
