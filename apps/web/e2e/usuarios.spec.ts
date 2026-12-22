import { expect, test } from "@playwright/test";
import { criarUsuarioDeOperacao, sessaoDeAdmin } from "./usuario";

/**
 * A tela de Usuários: criar, ler a lista por situação e conceder papel. Cada teste abre a própria
 * sessão de admin, e o que ele cria tem nome próprio — o banco é compartilhado, e a asserção não
 * pode depender do que outro teste deixou lá.
 */

test("cria usuário e mostra a senha temporária uma única vez", async ({ page }) => {
  const email = "criada-pela-tela@escola.test";
  await sessaoDeAdmin(page, "admin-cria@escola.test");
  await page.getByRole("link", { name: "Usuários", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Usuários", exact: true })).toBeVisible();

  await page.getByLabel("E-mail").fill(email);
  await page.getByLabel("Papel", { exact: true }).selectOption("professora");
  await page.getByRole("button", { name: "Criar usuário" }).click();

  // A senha aparece uma vez, num aviso, para o admin entregar em mão — sem e-mail transacional.
  await expect(page.getByText("Senha temporária — ela aparece uma única vez.")).toBeVisible();
  await expect(page.getByRole("row", { name: new RegExp(email) })).toContainText("Professora");

  // Ela é **estado da tela**: recarregar a tira. É o que "aparece uma vez" quer dizer.
  await page.reload();
  await expect(page.getByText("Senha temporária — ela aparece uma única vez.")).toHaveCount(0);
});

test("a lista recorta por situação, e desativar tira a conta do recorte", async ({ page }) => {
  const email = "some-da-lista@escola.test";
  criarUsuarioDeOperacao(email, "atendente");
  await sessaoDeAdmin(page, "admin-recorte@escola.test");
  await page.getByRole("link", { name: "Usuários", exact: true }).click();

  const linha = page.getByRole("row", { name: new RegExp(email) });
  await expect(linha).toContainText("Ativo");

  await linha.getByRole("button", { name: "Desativar" }).click();
  // O recorte padrão é "Ativos": a conta sai da lista, e a mensagem diz para onde ela foi — sem
  // isso, o admin acharia que a conta foi apagada.
  await expect(page.getByRole("status")).toContainText(`Acesso de ${email} desativado.`);
  await expect(page.getByRole("status")).toContainText("veja em Desativados");
  await expect(linha).toHaveCount(0);

  await page.getByLabel("Situação", { exact: true }).selectOption("desativados");
  await expect(page.getByRole("row", { name: new RegExp(email) })).toContainText("Desativado");
});

test("muda o papel, e a trilha registra de onde para onde", async ({ page }) => {
  const email = "muda-papel@escola.test";
  const admin = "admin-papel@escola.test";
  criarUsuarioDeOperacao(email, "atendente");
  await sessaoDeAdmin(page, admin);
  await page.getByRole("link", { name: "Usuários", exact: true }).click();

  const linha = page.getByRole("row", { name: new RegExp(email) });
  await linha.getByLabel(`Papel de ${email}`).selectOption("professora");
  await expect(page.getByRole("status")).toContainText(`Papel de ${email} alterado para Professora.`);

  // A trilha conta o ato **e** o de→para: "Papel alterado" sozinho deixaria a linha pela metade.
  await page.getByRole("link", { name: "Auditoria" }).click();
  const filtroDeAtor = page.getByLabel("Ator", { exact: true });
  await expect(filtroDeAtor.locator("option", { hasText: admin })).toHaveCount(1);
  await filtroDeAtor.selectOption({ label: admin });
  await page.getByLabel("Ação", { exact: true }).selectOption("user_role_changed");

  const alteracao = page.getByRole("row", { name: /Papel alterado/ });
  await expect(alteracao).toContainText(email);
  await expect(alteracao).toContainText("Atendente → Professora");
});
