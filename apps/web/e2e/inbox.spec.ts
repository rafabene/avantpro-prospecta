import { expect, test, type Page } from "@playwright/test";
import { entregar, envelopeDeEco, envelopeDeTexto } from "./canal";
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
 * A fila da inbox (F0.4): a tela que o atendente olha o dia inteiro, e a ordem dela é a do negócio
 * — tempo de espera, e não chegada da mensagem.
 *
 * As conversas entram pelo **webhook assinado**, que é a porta real de entrada: o banco do e2e
 * nasce vazio, e não há rota nossa que crie conversa. O banco é compartilhado e o teste não o
 * limpa: cada caso usa telefone próprio, e as asserções olham o que ele mesmo entregou.
 */

/** minutosAtras é o início da espera que a fila ordena; o `timestamp` da entrega é quem o define. */
function minutosAtras(minutos: number): Date {
  return new Date(Date.now() - minutos * 60_000);
}

/** idsDaFila lê a fila pela API, com a sessão da página, como a tela a lê. */
async function idsDaFila(page: Page): Promise<string[]> {
  const { status, corpo } = await chamarComASessao(page, "GET", "/api/v1/conversas?per_page=100");
  expect(status, JSON.stringify(corpo)).toBe(200);
  const pagina = corpo as { data: { id: string; contato: { telefone: string | null } }[] };
  return pagina.data.map((conversa) => conversa.id);
}

/** idDoContato acha a conversa daquele telefone na fila. */
async function idDoContato(page: Page, telefone: string): Promise<string> {
  const { corpo } = await chamarComASessao(page, "GET", "/api/v1/conversas?per_page=100");
  const pagina = corpo as { data: { id: string; contato: { telefone: string | null } }[] };
  const achada = pagina.data.find((conversa) => conversa.contato.telefone === telefone);
  expect(achada, `a conversa de ${telefone} deveria estar na fila`).toBeTruthy();
  return achada!.id;
}

test("a ordem da fila é a espera, não a chegada da mensagem", async ({ page, request }) => {
  // A **segunda** entrega é a que espera mais: se a tela ordenasse por chegada, ela viria depois —
  // e quem insiste passaria na frente de quem espera calado.
  await entregar(
    request,
    envelopeDeTexto({
      telefone: "+5511900000002",
      nome: "Bruno Lima",
      wamid: "wamid.fila.2",
      texto: "Oi, ainda tem vaga?",
      quando: minutosAtras(5),
    }),
  );
  await entregar(
    request,
    envelopeDeTexto({
      telefone: "+5511900000001",
      nome: "Ana Prado",
      wamid: "wamid.fila.1",
      texto: "Boa tarde! Gostaria de saber da turma de terça.",
      quando: minutosAtras(90),
    }),
  );

  await sessaoDeAdmin(page, "admin-fila-ordem@escola.test");
  // A inbox é a casa de quem atende: o login cai nela, sem item de menu a clicar.
  await expect(page.getByRole("heading", { name: "Inbox" })).toBeVisible();

  const daFila = page.getByRole("link", { name: /Ana Prado|Bruno Lima/ });
  await expect(daFila).toHaveCount(2);
  await expect(daFila.nth(0)).toHaveText("Ana Prado");
  await expect(daFila.nth(1)).toHaveText("Bruno Lima");

  // A linha diz a espera **correndo** e o estado; a conversa da fila ainda não tem dono.
  const primeira = page.getByRole("row").filter({ hasText: "Ana Prado" });
  await expect(primeira).toContainText("há 1 hora");
  await expect(primeira).toContainText("Aguardando atendimento");

  // E entrar numa conversa leva à tela dela — a da #80, que ainda é o lugar da tela.
  await daFila.nth(0).click();
  await expect(page.getByRole("heading", { name: "Conversa" })).toBeVisible();
  expect(page.url()).toMatch(/\/conversas\/[0-9a-f-]{36}$/);
});

test("a conversa respondida pelo app entra em atendimento, e assumir mostra o dono", async ({ page, request }) => {
  const telefone = "+5511900000003";
  // O atendente respondeu pelo celular: a conversa vira posse humana **sem dono** conhecido
  // (ADR-005) — é o estado que o bot e a cadência consultam para se calar.
  await entregar(
    request,
    envelopeDeEco({ telefone, wamid: "wamid.eco.1", texto: "Oi! Sexta temos vaga.", quando: minutosAtras(30) }),
  );

  await sessaoDeAdmin(page, "admin-fila-eco@escola.test");
  // Sem nome de perfil, o telefone é o que identifica quem escreveu; e sem dono, a posse é humana
  // mas de ninguém na inbox.
  const linha = page.getByRole("row").filter({ hasText: telefone });
  await expect(linha).toContainText("Em atendimento");
  await expect(linha.getByRole("cell").nth(3)).toHaveText("—");

  // Assumir na inbox põe dono: a posse passa a ser de quem está na sessão.
  const id = await idDoContato(page, telefone);
  const assumir = await chamarComASessao(page, "POST", `/api/v1/conversas/${id}/assumir`);
  expect(assumir.status, JSON.stringify(assumir.corpo)).toBe(200);
  await page.reload();
  await expect(page.getByRole("row").filter({ hasText: telefone })).toContainText("admin-fila-eco@escola.test");

  // E liberar devolve à fila: a espera conta de quando começou, e não de quando foi solta.
  const liberar = await chamarComASessao(page, "POST", `/api/v1/conversas/${id}/liberar`);
  expect(liberar.status, JSON.stringify(liberar.corpo)).toBe(200);
  await page.reload();
  await expect(page.getByRole("row").filter({ hasText: telefone })).toContainText("Aguardando atendimento");
});

test("encerrar tira da fila, e a fila vazia diz que não há ninguém esperando", async ({ page }) => {
  await sessaoDeAdmin(page, "admin-fila-vazia@escola.test");

  // A fila é esvaziada **pela porta da frente**: assumir e encerrar cada conversa que ainda está
  // nela. É o que o atendente faz, e é o que faz a fila ficar vazia de verdade — o caso não depende
  // do que os outros deixaram no banco.
  const daFila = await idsDaFila(page);
  expect(daFila.length, "os casos anteriores deveriam ter deixado conversas na fila").toBeGreaterThan(0);
  for (const id of daFila) {
    const assumir = await chamarComASessao(page, "POST", `/api/v1/conversas/${id}/assumir`);
    expect(assumir.status, `assumir ${id}: ${JSON.stringify(assumir.corpo)}`).toBe(200);
    const encerrar = await chamarComASessao(page, "POST", `/api/v1/conversas/${id}/encerrar`);
    expect(encerrar.status, `encerrar ${id}: ${JSON.stringify(encerrar.corpo)}`).toBe(200);
  }
  await page.reload();

  // O vazio diz o que está vazio e o que fazer: silêncio na tela é o que faz o atendente recarregar
  // a página para saber se ela está vazia ou quebrada.
  await expect(page.getByRole("status").filter({ hasText: "Ninguém esperando na fila." })).toBeVisible();
  await expect(page.getByRole("button", { name: "Atualizar" })).toBeVisible();
  await expect(page.getByRole("table")).toHaveCount(0);
});

test("quem não atende não alcança a conversa, e a inbox não aparece no menu", async ({ page }) => {
  const email = "professora-sem-inbox@escola.test";
  const temporaria = criarUsuarioDeOperacao(email, "professora");
  await entrar(page, email, temporaria);
  await preencherTroca(page, temporaria, SENHA_DEFINITIVA);
  await trocarSenha(page);
  await expectSenhaAtualizada(page);

  // A casa de quem não atende é a tela de boas-vindas, e o menu não oferece a inbox.
  await expect(page.getByRole("heading", { name: "Início" })).toBeVisible();
  const menu = page.getByRole("navigation", { name: "Área autenticada" });
  await expect(menu.getByRole("link", { name: "Inbox" })).toHaveCount(0);

  // Forçar a rota da conversa explica o papel necessário — recusa, e não erro: quem não fez nada de
  // errado não pode ver a tela culpar a sessão.
  await page.goto("/conversas/0190a000-0000-7000-8000-0000000000ff");
  await expect(page.getByRole("heading", { name: "Conversa" })).toBeVisible();
  await expect(page.getByRole("status").filter({ hasText: "A sua conta não alcança" })).toBeVisible();
});

test("o papel que muda no servidor vira a recusa na tela, e não erro", async ({ page }) => {
  await sessaoDeAdmin(page, "admin-vira-professora@escola.test");
  await expect(page.getByRole("heading", { name: "Inbox" })).toBeVisible();

  // O papel muda no servidor **com a tela aberta**, e a sessão do navegador ainda diz o antigo — é
  // a corrida que a API decide, não a tela. A próxima leitura da fila responde `403`, e o que a
  // pessoa vê é a recusa explicando o papel necessário, não um erro.
  const eu = await chamarComASessao(page, "GET", "/api/v1/users/me");
  const id = (eu.corpo as { id: string }).id;
  const mudanca = await chamarComASessao(page, "PATCH", `/api/v1/users/${id}`, { role: "professora" });
  expect(mudanca.status, JSON.stringify(mudanca.corpo)).toBe(200);

  // Ida e volta **dentro** da SPA: a casa é a inbox, e é a volta que refaz a leitura da fila.
  await page.getByRole("link", { name: "Auditoria" }).click();
  await expect(page.getByRole("heading", { name: "Auditoria" })).toBeVisible();
  await page.getByRole("link", { name: "Inbox" }).click();
  await expect(page.getByRole("status").filter({ hasText: "A sua conta não alcança" })).toBeVisible();
});
