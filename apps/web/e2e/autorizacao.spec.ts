import { expect, test } from "@playwright/test";
import { SENHA_DEFINITIVA, criarUsuarioDeOperacao, entrar, preencherTroca, trocarSenha } from "./usuario";

/**
 * O papel decide o que a pessoa alcança, e quem não é admin não alcança a administração.
 *
 * A UI **esconde** o que já é proibido (ADR-018) — o item não aparece no menu —, mas a decisão de
 * verdade é do servidor: forçar a rota não passa por ele, e o que a pessoa vê é a recusa, não erro.
 */

test("quem não é admin não vê o item no menu nem alcança as telas de administração", async ({ page }) => {
  const email = "atendente-comum@escola.test";
  const temporaria = criarUsuarioDeOperacao(email, "atendente");

  await entrar(page, email, temporaria);
  await preencherTroca(page, temporaria, SENHA_DEFINITIVA);
  await trocarSenha(page);
  await expect(page.getByRole("status")).toHaveText("Senha atualizada.");

  // O menu traz o que o papel alcança — e só: a casa aparece, as telas de administração não.
  const menu = page.getByRole("navigation", { name: "Área autenticada" });
  await expect(menu.getByText("Início")).toBeVisible();
  await expect(menu.getByRole("link", { name: "Usuários", exact: true })).toHaveCount(0);
  await expect(menu.getByRole("link", { name: "Auditoria" })).toHaveCount(0);

  // Forçar a rota explica o papel necessário, e o que a pessoa vê **não é erro**: é o papel fazendo
  // o seu trabalho — erro seria culpar quem não fez nada de errado.
  const telas = [
    ["/usuarios", "Usuários"],
    ["/auditoria", "Auditoria"],
  ] as const;
  for (const [rota, titulo] of telas) {
    await page.goto(rota);
    await expect(page.getByRole("heading", { name: titulo, exact: true })).toBeVisible();
    await expect(page.getByRole("status")).toContainText("A sua conta não alcança");
  }
});
