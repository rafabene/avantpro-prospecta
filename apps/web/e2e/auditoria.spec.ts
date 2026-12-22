import { expect, test } from "@playwright/test";
import { sessaoDeAdmin } from "./usuario";

/**
 * A tela de Auditoria: a trilha é de leitura, e cada linha precisa dizer **quem** fez, **o quê**,
 * **sobre quem** e **o que mudou**. É o que separa uma prova de um registro ilegível.
 *
 * O filtro por ator é o que isola a leitura: cada teste tem o seu admin, e o e-mail dele é único.
 */

test("a trilha mostra o autor, o alvo resolvido e o detalhe", async ({ page }) => {
  const admin = "admin-trilha@escola.test";
  const alvo = "alvo-da-trilha@escola.test";
  await sessaoDeAdmin(page, admin);

  // O ato: criar uma conta pela tela.
  await page.getByRole("link", { name: "Usuários", exact: true }).click();
  await page.getByLabel("E-mail").fill(alvo);
  await page.getByRole("button", { name: "Criar usuário" }).click();
  await expect(page.getByText("Senha temporária — ela aparece uma única vez.")).toBeVisible();

  await page.getByRole("link", { name: "Auditoria" }).click();
  const filtroDeAtor = page.getByLabel("Ator", { exact: true });
  // O filtro lista os usuários: esperar a opção evita escolher antes de a lista chegar.
  await expect(filtroDeAtor.locator("option", { hasText: admin })).toHaveCount(1);
  await filtroDeAtor.selectOption({ label: admin });
  await page.getByLabel("Ação", { exact: true }).selectOption("user_created");

  const criacao = page.getByRole("row", { name: /Usuário criado/ });
  await expect(criacao).toContainText(admin); // o autor
  await expect(criacao).toContainText(alvo); // o alvo, resolvido no e-mail
});

test("a criação pela operação não tem ator, e o detalhe diz que foi ela", async ({ page }) => {
  const admin = "operacao-trilha@escola.test";
  await sessaoDeAdmin(page, admin);

  await page.getByRole("link", { name: "Auditoria" }).click();
  await page.getByLabel("Ação", { exact: true }).selectOption("user_created");

  // O comando de operação cria o primeiro usuário **sem ator**: quem age é a operação, e não
  // alguém com sessão. Sobra ao detalhe dizer isso — sem o rótulo, a coluna mostraria a palavra
  // "bootstrap", e o alvo seria só um id em vez do e-mail.
  const daOperacao = page
    .getByRole("row")
    .filter({ hasText: "pelo comando de operação" })
    .filter({ hasText: admin });
  await expect(daOperacao).toHaveCount(1);
});

test("o vazio diz que não há nada para o filtro, e não fica em branco", async ({ page }) => {
  await sessaoDeAdmin(page, "admin-vazio@escola.test");
  await page.getByRole("link", { name: "Auditoria" }).click();

  // Ação que ninguém praticou ainda: a lista vazia é estado, e a tela diz qual.
  await page.getByLabel("Ação", { exact: true }).selectOption("user_reactivated");
  await expect(page.getByRole("status")).toContainText("Nada registrado para este filtro.");
});
