import { expect, test, type Locator, type Page } from "@playwright/test";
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
 * A tela do playbook (#101, ADR-024): o roteiro inteiro num formulário só, salvo de uma vez pelo `PUT`
 * do conjunto.
 *
 * O que o e2e prova: **editar pela tela vale na hora** — o servidor passa a ler o playbook como ele
 * foi salvo, sem restart, e a leitura seguinte confirma —, e a **recusa `422` aparece no campo** sem
 * tocar o banco (o `PUT` é tudo ou nada, e nada é gravado nem auditado na violação).
 *
 * Ele também é o que prova o **desenho da tela**, que é o desta issue: o formulário é longo e a tela
 * **fecha** o que está pronto — 43 mensagens em cartões, agrupadas pelo momento do atendimento —, e
 * por isso a recusa do conjunto **não pode** ficar escondida: o cartão que a causou abre sozinho, e a
 * seção diz "corrija aqui". E o encanamento não é campo: não existe "Posição" para digitar, e a chave
 * (`q_nome`, `boas_vindas`) só aparece como texto, no detalhe técnico.
 *
 * O playbook é **um só**, compartilhado pelos quatro trabalhadores — por isso só este arquivo o edita,
 * e os casos dele rodam em série (dentro do arquivo a ordem é preservada). Nenhum outro caso lê o
 * roteiro. As edições são por valor **absoluto**, e não por acréscimo, para o caso ser idempotente sob
 * retry.
 */

/** O texto novo do `boas_vindas`: um valor absoluto, para reexecutar não duplicar nada. */
const TEXTO_NOVO = "Olá! Este texto foi editado pela tela do playbook.";

/** O gatilho do `boas_vindas` é o que a tela mostra no lugar da chave: é por ele que se acha o cartão. */
const QUANDO_BOAS_VINDAS = "Quando sai: Primeira mensagem da pessoa, por palavra-chave ou por anúncio.";
/** O grupo em que ele vive, que é o que a tela mostra antes ainda da lista. */
const GRUPO_BOAS_VINDAS = "Entrada";

/** navegarParaPlaybook entra pela tela, pelo menu — e espera o formulário carregar. */
async function navegarParaPlaybook(page: Page): Promise<void> {
  const menu = page.getByRole("navigation", { name: "Área autenticada" });
  await menu.getByRole("link", { name: "Playbook" }).click();
  await expect(page.getByRole("heading", { name: "Playbook" })).toBeVisible();
  // O formulário só aparece depois de a leitura responder; os títulos das seções provam que chegou.
  await expect(page.getByRole("heading", { name: "O que a escola escreve sobre si" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Mensagens do roteiro" })).toBeVisible();
}

/** O cartão de uma mensagem, achado pelo **gatilho** — a chave não é rótulo de nada na tela. */
function cartaoDaMensagem(page: Page, quando: string): Locator {
  return page.locator("li").filter({ hasText: quando });
}

/**
 * abrirMensagem abre o cartão de uma mensagem e o devolve. O **grupo** vem antes: as duas coisas
 * nascem fechadas (é o que faz 43 formulários caberem numa página), e o cartão fechado nem está no
 * DOM — abrir o grupo é o primeiro clique de quem edita.
 */
async function abrirMensagem(page: Page, grupo: string, quando: string): Promise<Locator> {
  const cabecalhoDoGrupo = page.getByRole("button", { name: new RegExp(`^${grupo}`) });
  if ((await cabecalhoDoGrupo.getAttribute("aria-expanded")) !== "true") {
    await cabecalhoDoGrupo.click();
  }
  await expect(cabecalhoDoGrupo).toHaveAttribute("aria-expanded", "true");

  const cartao = cartaoDaMensagem(page, quando);
  const cabecalho = cartao.getByRole("button").first();
  if ((await cabecalho.getAttribute("aria-expanded")) !== "true") {
    await cabecalho.click();
  }
  await expect(cabecalho).toHaveAttribute("aria-expanded", "true");
  return cartao;
}

test("editar o playbook pela tela vale na hora", async ({ page }) => {
  await sessaoDeAdmin(page, "admin-playbook-edita@escola.test");
  await navegarParaPlaybook(page);

  // O encanamento não é campo: não há "Posição" para digitar, nem "Nome (a chave)". A ordem é a
  // posição na lista, e a chave é **texto**, no detalhe técnico do cartão.
  await expect(page.getByLabel("Posição")).toHaveCount(0);
  await expect(page.getByRole("textbox", { name: /nome \(a chave\)/ })).toHaveCount(0);
  const perguntaDoNome = page.locator("fieldset").filter({ hasText: "E o nome de quem vai dançar?" });
  await expect(perguntaDoNome.getByText("q_nome", { exact: true })).toHaveCount(1);

  // O resumo do topo é o que a escola abre a tela para ver: o que falta. Os nove textos da escola vêm
  // do seed — o dado do piloto —, então **nenhum** nasce em branco: nenhuma mensagem fica parada por
  // falta de texto da escola. O que continua pendente é o **modelo**: `utility` e `marketing` esperam
  // a aprovação do WhatsApp.
  await expect(page.getByRole("link", { name: "O que a escola escreve sobre si" })).toBeVisible();
  await expect(page.getByText("9 preenchidos")).toBeVisible();
  await expect(page.getByText(/ainda não saem/).first()).toBeVisible();

  // O título da pergunta é o texto dela, e não a chave — é o que a escola reconhece.
  await expect(page.getByRole("button", { name: "Mover a 1ª pergunta para baixo" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Mover a 2ª pergunta para cima" })).toBeVisible();

  // Edita a configuração, um texto, uma palavra-chave, um texto da escola, e reordena as perguntas.
  await page.getByLabel("Voltar a falar com a família depois de (meses)").fill("7");
  await page
    .getByRole("textbox", { name: "Qual o nome da escola, como ele aparece nas mensagens?", exact: true })
    .fill("Escola Piloto de Dança");
  // O cartão é achado pelo gatilho; o rótulo do texto é o título dele.
  const boasVindas = await abrirMensagem(page, GRUPO_BOAS_VINDAS, QUANDO_BOAS_VINDAS);
  await boasVindas.getByRole("textbox", { name: /texto da mensagem/ }).fill(TEXTO_NOVO);
  // A palavra-chave 2 (JAZZ, no seed) vira HIPHOP: duas palavras que casam a mesma entrada seriam
  // recusadas, e a tela recusa no servidor.
  await page.getByRole("textbox", { name: "Palavra-chave 2", exact: true }).fill("HIPHOP");
  // A ordem é a posição na lista: mover a 1ª pergunta para baixo troca o roteiro, sem digitar número.
  await page.getByRole("button", { name: "Mover a 1ª pergunta para baixo" }).click();

  await page.getByRole("button", { name: "Salvar" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Playbook salvo." })).toBeVisible();

  // A tela diz que a mudança já vale — sem rascunho nem publicar.
  await expect(page.getByText(/As mudanças valem na hora, sem rascunho nem publicar/)).toBeVisible();

  // Reload prova a persistência; o GET prova que o servidor passou a **ler** o novo roteiro na hora.
  await page.reload();
  await expect(page.getByLabel("Voltar a falar com a família depois de (meses)")).toHaveValue("7");
  await expect(
    page.getByRole("textbox", { name: "Qual o nome da escola, como ele aparece nas mensagens?", exact: true }),
  ).toHaveValue("Escola Piloto de Dança");
  await expect(page.getByRole("textbox", { name: "Palavra-chave 2", exact: true })).toHaveValue("HIPHOP");
  // A ordem movida continua sendo a da tela, e o título da 1ª pergunta passou a ser o da `q_modalidade`.
  await expect(page.getByRole("button", { name: "Mover a 1ª pergunta para cima" })).toBeDisabled();

  const { corpo } = await chamarComASessao(page, "GET", "/api/v1/playbook");
  const lido = corpo as {
    retorno_meses: number;
    palavras_chave: string[];
    textos_da_escola: { marcador: string; valor: string }[];
    perguntas: { ordem: number; nome: string }[];
    mensagens: { nome: string; texto: string }[];
  };
  expect(lido.retorno_meses).toBe(7);
  expect(lido.palavras_chave).toContain("HIPHOP");
  expect(lido.palavras_chave).not.toContain("JAZZ");
  expect(lido.textos_da_escola.find((t) => t.marcador === "ESCOLA")?.valor).toBe("Escola Piloto de Dança");
  expect(lido.mensagens.find((m) => m.nome === "boas_vindas")?.texto).toBe(TEXTO_NOVO);
  // A pergunta que estava em primeiro desceu: a `q_modalidade` é a 1ª, e a `q_nome` é a 2ª — com a
  // `ordem` que a tela mandou, que é a posição na lista.
  expect(lido.perguntas.map((p) => p.nome)).toEqual(["q_modalidade", "q_nome", "q_experiencia", "q_horario"]);
  expect(lido.perguntas.map((p) => p.ordem)).toEqual([1, 2, 3, 4]);
});

test("o roteiro inválido é recusado no campo, e o banco não fica meio-editado", async ({ page }) => {
  await sessaoDeAdmin(page, "admin-playbook-invalido@escola.test");
  await navegarParaPlaybook(page);

  const antes = await chamarComASessao(page, "GET", "/api/v1/playbook");

  // Duas violações de uma vez, em duas seções diferentes: a palavra-chave que casa a mesma entrada
  // (ignorando caixa e acento) e o texto de mensagem vazio — esta **dentro** de um cartão, que é
  // justamente o que a tela fecha. O servidor recusa as duas, e a tela mostra as duas.
  await page.getByRole("textbox", { name: "Palavra-chave 2", exact: true }).fill("ballet");
  const boasVindas = await abrirMensagem(page, GRUPO_BOAS_VINDAS, QUANDO_BOAS_VINDAS);
  await boasVindas.getByRole("textbox", { name: /texto da mensagem/ }).fill("");

  // E o grupo e o cartão são **fechados de novo** antes de salvar: o que o caso prova é que é a
  // recusa que reabre o que esconde o campo — e não a mão de quem acabou de editá-lo.
  const grupoDaEntrada = page.getByRole("button", { name: /^Entrada/ });
  await boasVindas.getByRole("button").first().click();
  await grupoDaEntrada.click();
  await expect(grupoDaEntrada).toHaveAttribute("aria-expanded", "false");

  await page.getByRole("button", { name: "Salvar" }).click();

  // A recusa chega com texto, colada no campo — e não no topo do formulário.
  await expect(
    page.getByText('Esta palavra é a mesma que "BALLET" depois de ignorar caixa e acento.'),
  ).toBeVisible();
  await expect(page.getByText("O texto da mensagem não pode ficar vazio.")).toBeVisible();

  // O que estava fechado abriu sozinho, e a seção e o grupo dizem onde está o erro: a recusa do
  // **conjunto** não pode virar um "não salvou" sem lugar apontado.
  await expect(page.locator("#mensagens").getByText("corrija aqui").first()).toBeVisible();
  await expect(grupoDaEntrada).toHaveAttribute("aria-expanded", "true");
  await expect(boasVindas.getByRole("textbox", { name: /texto da mensagem/ })).toBeVisible();
  await expect(boasVindas.getByText("corrija aqui")).toBeVisible();
  await expect(grupoDaEntrada).toContainText("corrija aqui");
  // E o resumo do topo marca a seção recusada.
  await expect(page.getByRole("link", { name: "Mensagens do roteiro" })).toBeVisible();
  await expect(page.locator("nav[aria-label='O que há nesta tela']").getByText("corrija aqui").first()).toBeVisible();

  // E o banco **não** foi tocado: a gravação é tudo ou nada, e a violação não grava nem audita.
  const depois = await chamarComASessao(page, "GET", "/api/v1/playbook");
  expect(depois).toEqual(antes);
});

test("a professora não alcança o playbook, e o item não aparece no menu", async ({ page }) => {
  const email = "professora-sem-playbook@escola.test";
  const temporaria = criarUsuarioDeOperacao(email, "professora");
  await entrar(page, email, temporaria);
  await preencherTroca(page, temporaria, SENHA_DEFINITIVA);
  await trocarSenha(page);
  await expectSenhaAtualizada(page);

  // A UI esconde o que já é proibido (ADR-018): o playbook é configuração do admin.
  const menu = page.getByRole("navigation", { name: "Área autenticada" });
  await expect(menu.getByRole("link", { name: "Playbook" })).toHaveCount(0);

  // Forçar a rota explica o papel necessário — recusa, e não erro.
  await page.goto("/playbook");
  await expect(page.getByRole("heading", { name: "Playbook" })).toBeVisible();
  await expect(page.getByRole("status").filter({ hasText: "A sua conta não alcança" })).toBeVisible();
});
