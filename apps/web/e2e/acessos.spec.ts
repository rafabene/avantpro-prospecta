import { expect, test } from "@playwright/test";
import {
  SENHA_DEFINITIVA,
  SENHA_TROCADA,
  criarUsuarioDeOperacao,
  entrar,
  preencherTroca,
  sair,
  sessaoDeAdmin,
  trocarSenha,
} from "./usuario";

/**
 * Entrar, a credencial recusada e a troca de senha — no primeiro acesso e depois dele.
 *
 * Cada teste cria o próprio usuário pelo comando de operação e não depende do que outro deixou.
 */

test("recusa a credencial com o mesmo texto para e-mail inexistente e senha errada", async ({ page }) => {
  // O texto é **um só** para os dois casos por decisão da ADR-018: dizer qual dos dois falhou
  // seria contar a quem sonda quais e-mails existem. A tela não pode desfazer isso.
  await entrar(page, "ninguem@escola.test", "senha-de-teste-123");
  await expect(page.getByRole("alert")).toHaveText("E-mail ou senha inválidos.");
});

test("sem sessão, a guarda leva ao login dizendo por quê, e a mensagem é consumida", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Entrar" })).toBeVisible();
  await expect(page.getByRole("status")).toHaveText("Sua sessão expirou. Entre de novo.");

  // A mensagem do sistema mora no estado da navegação e é **consumida**: `location.state` é
  // `history.state`, e o navegador o preserva — sem consumir, um F5 a ressuscitaria.
  await page.reload();
  await expect(page.getByRole("heading", { name: "Entrar" })).toBeVisible();
  await expect(page.getByRole("status")).toHaveCount(0);
});

test("no primeiro acesso, entrar leva à troca, e a troca encerra o primeiro acesso", async ({ page }) => {
  const email = "primeiro-acesso@escola.test";
  const temporaria = criarUsuarioDeOperacao(email, "atendente");

  await entrar(page, email, temporaria);
  // O lugar de quem tem senha temporária é a troca, e nada mais — a API exige.
  await expect(page.getByRole("heading", { name: "Troca de senha" })).toBeVisible();

  // Regra só da tela: as duas novas precisam bater **antes** de gastar a requisição (o navegador
  // não expressa isto, e o contrato não cobre).
  await preencherTroca(page, temporaria, SENHA_DEFINITIVA, "outra-coisa-qualquer-123");
  await trocarSenha(page);
  await expect(page.getByRole("alert")).toHaveText("As duas senhas novas não são iguais.");

  // Senha atual errada tem **o texto dela**: com o mesmo código de "sem sessão", a tela mandava
  // entrar de novo — culpando a sessão por uma senha digitada errada.
  await preencherTroca(page, "senha-errada-de-proposito", SENHA_DEFINITIVA);
  await trocarSenha(page);
  await expect(page.getByRole("alert")).toHaveText("A senha atual não confere.");

  // A troca certa é liberada e **rotaciona** a sessão: quem acabou de provar quem é continua
  // dentro, e não é mandado ao login logo depois de trocar a própria senha.
  await preencherTroca(page, temporaria, SENHA_DEFINITIVA);
  await trocarSenha(page);
  await expect(page.getByRole("status")).toHaveText("Senha atualizada.");

  // E o primeiro acesso acabou: a senha temporária deixou de valer.
  await sair(page);
  await entrar(page, email, temporaria);
  await expect(page.getByRole("alert")).toHaveText("E-mail ou senha inválidos.");
});

test("depois do primeiro acesso, trocar a senha continua valendo, e a nova é a que entra", async ({ page }) => {
  const email = "troca-depois@escola.test";
  await sessaoDeAdmin(page, email);

  // A troca existe como rota, mas **não há item de menu** que leve até ela depois do primeiro
  // acesso — o caminho é a URL. (Lacuna conhecida; a tela de Acessos entra com a F0.1.)
  await page.goto("/troca-de-senha");
  await preencherTroca(page, SENHA_DEFINITIVA, SENHA_TROCADA);
  await trocarSenha(page);
  await expect(page.getByRole("status")).toHaveText("Senha atualizada.");

  await sair(page);
  await entrar(page, email, SENHA_TROCADA);
  await expect(page.getByText(email)).toBeVisible();
});
