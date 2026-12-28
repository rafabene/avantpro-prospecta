import { expect, test, type Page } from "@playwright/test";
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
 * A tela de Usuários: criar, ler a lista por situação, conceder papel e redefinir a senha. Cada teste abre a própria
 * sessão de admin, e o que ele cria tem nome próprio — o banco é compartilhado, e a asserção não
 * pode depender do que outro teste deixou lá.
 */

/**
 * acharNaLista carrega as páginas até a linha daquele e-mail aparecer.
 *
 * A lista ordena por e-mail e pagina de vinte em vinte, e o caso **não** pode depender de o usuário
 * dele cair na primeira página: era assim que a suíte passava com vinte pessoas e falhava com
 * vinte e uma. A espera é pela resposta da lista — clicar e torcer deixaria a asserção correndo com
 * a leitura.
 *
 * A lista pagina por **chave** — o cursor é o e-mail da última linha lida —, e não por
 * deslocamento: usuário criado por outro caso no meio da paginação não empurra linha para o vão
 * entre as páginas. Uma leitura basta; recarregar e reler deixou de ser necessário.
 */
async function acharNaLista(page: Page, email: string) {
  // A espera é pela **tela de Usuários**, e não por "uma tabela": a inbox também é uma tabela, e a
  // espera genérica podia ser satisfeita por ela — o laço então concluía que a linha não está e que
  // não há mais páginas antes de a lista renderizar.
  await expect(page.getByRole("heading", { name: "Quem tem acesso" })).toBeVisible();
  // A lista só é autoritativa depois de **renderizada**: enquanto carrega, não há linha nem botão,
  // e o laço concluiria "não há mais páginas" com a leitura ainda em curso. A tabela é a âncora.
  await expect(page.getByRole("table")).toBeVisible();

  const linha = page.getByRole("row", { name: new RegExp(email) });
  const mais = page.getByRole("button", { name: "Carregar mais" });
  for (let pagina = 0; pagina < 20; pagina++) {
    if ((await linha.count()) > 0 || (await mais.count()) === 0) {
      break;
    }
    const antes = await page.getByRole("row").count();
    await Promise.all([
      page.waitForResponse((resposta) => resposta.url().includes("/api/v1/users") && resposta.status() === 200),
      mais.click(),
    ]);
    // A resposta chegou, mas o React ainda vai renderizar: espera a página nova entrar na tabela
    // antes de decidir de novo — a leitura seguinte não pode correr com o React.
    await expect.poll(() => page.getByRole("row").count()).toBeGreaterThan(antes);
  }
  return linha;
}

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
  await expect(await acharNaLista(page, email)).toContainText("Professora");

  // Ela é **estado da tela**: recarregar a tira. É o que "aparece uma vez" quer dizer.
  await page.reload();
  await expect(page.getByText("Senha temporária — ela aparece uma única vez.")).toHaveCount(0);
});

test("a lista recorta por situação, e desativar tira a conta do recorte", async ({ page }) => {
  const email = "some-da-lista@escola.test";
  criarUsuarioDeOperacao(email, "atendente");
  await sessaoDeAdmin(page, "admin-recorte@escola.test");
  await page.getByRole("link", { name: "Usuários", exact: true }).click();

  const linha = await acharNaLista(page, email);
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

  const linha = await acharNaLista(page, email);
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

test("redefine a senha: a sessão de antes cai, e a temporária leva à troca", async ({ page, browser }) => {
  const email = "esqueceu-a-senha@escola.test";
  const admin = "admin-redefine@escola.test";

  // A pessoa tem sessão aberta **no navegador dela**: é essa sessão que a redefinição derruba.
  // O contexto criado à mão não herda o `use` da configuração, então o endereço vai explícito.
  const doUsuario = await browser.newContext({ baseURL: test.info().project.use.baseURL });
  const pessoa = await doUsuario.newPage();
  const temporaria = criarUsuarioDeOperacao(email, "atendente");
  await entrar(pessoa, email, temporaria);
  await preencherTroca(pessoa, temporaria, SENHA_DEFINITIVA);
  await trocarSenha(pessoa);
  await expectSenhaAtualizada(pessoa);

  await sessaoDeAdmin(page, admin);
  await page.getByRole("link", { name: "Usuários", exact: true }).click();
  const linha = await acharNaLista(page, email);
  await linha.getByRole("button", { name: "Redefinir senha" }).click();
  // Derrubar a sessão de alguém pede confirmação, e a confirmação diz o efeito.
  await expect(linha).toContainText(`As sessões de ${email} caem agora`);
  await linha.getByRole("button", { name: "Confirmar redefinição" }).click();

  await expect(page.getByText(`Senha temporária de ${email} — ela aparece uma única vez.`)).toBeVisible();
  const nova = (await page.getByLabel("Senha temporária").textContent())?.trim() ?? "";
  expect(nova, "a tela deveria mostrar a senha temporária").not.toBe("");

  // A sessão de antes caiu no servidor: a próxima navegação da pessoa volta ao login.
  await pessoa.goto("/");
  await expect(pessoa.getByRole("heading", { name: "Entrar" })).toBeVisible();

  // A senha antiga deixou de valer, e a temporária leva à troca obrigatória.
  await entrar(pessoa, email, SENHA_DEFINITIVA);
  await expect(pessoa.getByRole("alert")).toHaveText("E-mail ou senha inválidos.");
  await entrar(pessoa, email, nova);
  await expect(pessoa.getByRole("heading", { name: "Troca de senha" })).toBeVisible();
  await doUsuario.close();

  // A trilha registra o ato com o ator e o alvo.
  await page.getByRole("link", { name: "Auditoria" }).click();
  await page.getByLabel("Ator", { exact: true }).selectOption({ label: admin });
  await page.getByLabel("Ação", { exact: true }).selectOption("user_password_reset");
  await expect(page.getByRole("row", { name: /Senha redefinida/ })).toContainText(email);

  // A senha era estado da tela: voltar a Usuários não a traz de volta.
  await page.getByRole("link", { name: "Usuários", exact: true }).click();
  await expect(page.getByLabel("Senha temporária")).toHaveCount(0);
});
