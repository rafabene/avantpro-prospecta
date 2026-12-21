import { expect, test } from "@playwright/test";
import { EMAIL_DE_TESTE, SENHA_DEFINITIVA, lerSenhaTemporaria } from "./usuario";

/**
 * O caminho inteiro da tela de Acessos, num teste só e em ordem: o login muda o estado do
 * usuário (a senha temporária deixa de valer), então separar em casos faria um depender da
 * ordem de execução dos outros. Aqui a ordem é do próprio roteiro.
 *
 * Ele também é o contrato mínimo do harness — tela, API e **banco** de pé, na mesma execução —,
 * porque a recusa do login exige o processo, o `Origin` aceito e a consulta ao banco.
 */
test("recusa credencial errada, entra com a temporária, obriga a troca e entra de novo", async ({
  page,
}) => {
  await page.goto("/");

  // 1. Sem sessão, a guarda manda ao login: `/me` responde 401, e a tela vai para lá.
  await expect(page.getByRole("heading", { name: "Entrar" })).toBeVisible();
  await expect(page.getByLabel("E-mail")).toBeVisible();

  // 1a. A mensagem do sistema é **consumida**: não volta num reload, porque a tela apaga o estado
  //     do histórico ao lê-la (`location.state` é `history.state`, e o navegador o preserva).
  await expect(page.getByRole("status")).toHaveText("Sua sessão expirou. Entre de novo.");
  await page.reload();
  await expect(page.getByRole("heading", { name: "Entrar" })).toBeVisible();
  await expect(page.getByRole("status")).toHaveCount(0);

  // 1b. E ela **morre quando a tela age**: um novo caminho pela guarda a traz de volta, e o
  //     primeiro envio a tira — o aviso não compete com o erro que acabou de aparecer.
  await page.goto("/");
  await expect(page.getByRole("status")).toHaveText("Sua sessão expirou. Entre de novo.");

  // 2. A recusa da API, com o texto que é o **mesmo** para e-mail inexistente e senha errada
  //    (ADR-018). A repetição cobre a API subindo antes do banco aceitar conexão (ADR-022).
  await expect(async () => {
    await page.getByLabel("E-mail").fill("ninguem@escola.test");
    await page.getByLabel("Senha").fill("senha-de-teste-123");
    await page.getByRole("button", { name: "Entrar" }).click();
    await expect(page.getByRole("alert")).toHaveText("E-mail ou senha inválidos.");
    await expect(page.getByRole("status")).toHaveCount(0);
    // A âncora é o **formulário**, não o último input: logo abaixo do campo de senha o erro leria
    // como "senha errada", e a mensagem é sobre a credencial inteira (ADR-018).
    const erro = await page.getByRole("alert").boundingBox();
    const campo = await page.getByLabel("E-mail").boundingBox();
    expect(erro && campo && erro.y < campo.y).toBe(true);
  }).toPass({ timeout: 30_000 });

  // 3. A senha temporária entra — e o lugar é a troca, e nada mais.
  await page.getByLabel("E-mail").fill(EMAIL_DE_TESTE);
  await page.getByLabel("Senha").fill(lerSenhaTemporaria());
  await page.getByRole("button", { name: "Entrar" }).click();
  await expect(page.getByRole("heading", { name: "Troca de senha" })).toBeVisible();

  // 3a. A confirmação é da tela: as duas novas precisam bater **antes** de gastar a requisição.
  await page.getByLabel("Senha atual").fill(lerSenhaTemporaria());
  await page.getByLabel("Senha nova (mínimo 12 caracteres)").fill(SENHA_DEFINITIVA);
  await page.getByLabel("Repita a senha nova").fill("outra-coisa-qualquer-123");
  await page.getByRole("button", { name: "Trocar senha" }).click();
  await expect(page.getByRole("alert")).toHaveText("As duas senhas novas não são iguais.");

  // 3b. Senha atual errada tem **o texto dela**: antes, a API devolvia o mesmo código de "sem
  //     sessão" e a tela mandava entrar de novo — culpando a sessão por uma senha digitada errada.
  await page.getByLabel("Senha atual").fill("senha-errada-de-proposito");
  await page.getByLabel("Senha nova (mínimo 12 caracteres)").fill(SENHA_DEFINITIVA);
  await page.getByLabel("Repita a senha nova").fill(SENHA_DEFINITIVA);
  await page.getByRole("button", { name: "Trocar senha" }).click();
  await expect(page.getByRole("alert")).toHaveText("A senha atual não confere.");

  // 4. Trocar revoga **todas** as sessões, inclusive a de quem trocou: o caminho é o login.
  await page.getByLabel("Senha atual").fill(lerSenhaTemporaria());
  await page.getByLabel("Senha nova (mínimo 12 caracteres)").fill(SENHA_DEFINITIVA);
  await page.getByLabel("Repita a senha nova").fill(SENHA_DEFINITIVA);
  await page.getByRole("button", { name: "Trocar senha" }).click();

  // 5. A sessão foi **rotacionada**: a pessoa continua dentro, e o aviso de sucesso aparece aqui.
  await expect(page.getByRole("status")).toHaveText("Senha atualizada.");

  // 6. Sair encerra a sessão na hora, e a senha **nova** é a que entra.
  await page.getByRole("button", { name: "Sair" }).click();
  await expect(page.getByLabel("E-mail")).toBeVisible();
  await page.getByLabel("E-mail").fill(EMAIL_DE_TESTE);
  await page.getByLabel("Senha").fill(SENHA_DEFINITIVA);
  await page.getByRole("button", { name: "Entrar" }).click();
  await expect(page.getByText(EMAIL_DE_TESTE)).toBeVisible();
});
