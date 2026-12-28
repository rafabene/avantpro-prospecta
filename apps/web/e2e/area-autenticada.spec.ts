import { expect, test } from "@playwright/test";
import { sair, sessaoDeAdmin } from "./usuario";

/**
 * A casca da área autenticada (F0.1): o cabeçalho, o menu com o que o papel alcança, a navegação e
 * o "Sair".
 */

test("o menu leva às telas do papel, e sair encerra a sessão no servidor", async ({ page }) => {
  const email = "shell@escola.test";
  await sessaoDeAdmin(page, email);

  // O cabeçalho diz quem entrou, e o menu traz o que o admin alcança — a casa como item atual. A
  // casa de quem atende é a **inbox** (F0.4): é ela que abre no login, e é ela o item atual.
  await expect(page.getByText(email)).toBeVisible();
  const menu = page.getByRole("navigation", { name: "Área autenticada" });
  await expect(menu.getByText("Inbox")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Inbox" })).toBeVisible();
  await expect(menu.getByRole("link", { name: "Usuários", exact: true })).toHaveCount(1);
  await expect(menu.getByRole("link", { name: "Auditoria" })).toHaveCount(1);

  // Navegar: a tela muda, e o item atual deixa de ser link.
  await menu.getByRole("link", { name: "Auditoria" }).click();
  await expect(page.getByRole("heading", { name: "Auditoria" })).toBeVisible();
  await expect(menu.getByText("Auditoria")).toBeVisible();
  await expect(menu.getByRole("link", { name: "Auditoria" })).toHaveCount(0);

  // A mensagem do sistema é da tela onde a pessoa **chegou** ("Senha atualizada.", do primeiro
  // acesso): navegar a termina. Sem isto ela ficaria no cabeçalho pelo resto da sessão — e o
  // sintoma, nas outras telas, seria um `status` a mais competindo com o da própria tela.
  await expect(page.getByText("Senha atualizada.")).toHaveCount(0);

  // E a volta para a casa também é pelo menu.
  await menu.getByRole("link", { name: "Inbox" }).click();
  await expect(page.getByRole("heading", { name: "Inbox" })).toBeVisible();

  // Sair invalida a sessão **no servidor**: guardar o cookie antes e devolvê-lo depois do logout é o
  // que separa "o servidor encerrou" de "o navegador esqueceu". Com o cookie de volta, o servidor
  // tem de recusar.
  const daSessao = (await page.context().cookies()).find((cookie) => cookie.name === "__Host-session");
  expect(daSessao, "o login deveria ter deixado o cookie da sessão").toBeTruthy();

  await sair(page);
  await page.context().addCookies([daSessao!]);
  await page.goto("/auditoria");
  await expect(page.getByRole("heading", { name: "Entrar" })).toBeVisible();
});
