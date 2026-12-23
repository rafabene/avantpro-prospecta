import { expect, test, type Page } from "@playwright/test";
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

test("a API recusa quem não é admin, e a tela não é a barreira", async ({ page }) => {
  const email = "atendente-api@escola.test";
  const temporaria = criarUsuarioDeOperacao(email, "atendente");

  await entrar(page, email, temporaria);
  await preencherTroca(page, temporaria, SENHA_DEFINITIVA);
  await trocarSenha(page);
  await expect(page.getByRole("status")).toHaveText("Senha atualizada.");

  // A tela esconde, mas quem decide é o servidor: a leitura da lista responde 403, com o código do
  // catálogo. É a prova que o teste de handler dá in-process, agora na stack de pé.
  const leitura = await page.evaluate(async () => {
    const resposta = await fetch("/api/v1/users", { headers: { Accept: "application/json" } });
    return { status: resposta.status, code: (await resposta.json()).code as string };
  });
  expect(leitura.status).toBe(403);
  expect(leitura.code).toBe("FORBIDDEN");

  // As escritas também: desativar alguém e redefinir a senha de alguém — esta é tomar a conta dele.
  const alvo = "00000000-0000-4000-8000-0000000000ff";
  for (const [metodo, caminho, corpo] of [
    ["PATCH", `/api/v1/users/${alvo}`, { active: false }],
    ["POST", `/api/v1/users/${alvo}/password`, undefined],
  ] as const) {
    const escrita = await escrever(page, metodo, caminho, corpo);
    expect(escrita.status, `${metodo} ${caminho}`).toBe(403);
    expect(escrita.code, `${metodo} ${caminho}`).toBe("FORBIDDEN");
  }
});

/**
 * escrever manda uma escrita com a sessão da página. Ela exige o token de CSRF, que o front lê do
 * cookie que a API escreveu para isso: o código tem de ser `FORBIDDEN` (papel), e não
 * `INVALID_CSRF` — um token faltando esconderia a recusa que o teste quer provar.
 */
async function escrever(
  page: Page,
  metodo: string,
  caminho: string,
  corpo: unknown,
): Promise<{ status: number; code: string }> {
  return page.evaluate(
    async ({ metodo, caminho, corpo }) => {
      const csrf = document.cookie
        .split("; ")
        .find((parte) => parte.startsWith("__Host-csrf="))
        ?.slice("__Host-csrf=".length);
      const resposta = await fetch(caminho, {
        method: metodo,
        headers: {
          "Content-Type": "application/json",
          "X-CSRF-Token": csrf ? decodeURIComponent(csrf) : "",
        },
        body: corpo === undefined ? undefined : JSON.stringify(corpo),
      });
      return { status: resposta.status, code: (await resposta.json()).code as string };
    },
    { metodo, caminho, corpo },
  );
}
