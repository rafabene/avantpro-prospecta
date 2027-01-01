import { expect, test, type APIRequestContext, type Page } from "@playwright/test";
import {
  controlarJanela,
  entregar,
  envelopeDeTexto,
  enviadosNoProvedor,
  limparProvedor,
} from "./canal";
import { chamarComASessao, sessaoDeAdmin } from "./usuario";

/**
 * O compositor (#81): o **modo é do servidor** — janela de mensagem livre aberta dá texto livre,
 * fechada dá template aprovado, e fora da janela não existe campo de texto.
 *
 * O provedor é o **falso** (`apps/api/cmd/provedor-falso`), e é isso que faz o envio ser aceito de
 * verdade: sem ele, todo envio bateria na rede real e falharia. O adaptador é o de verdade — o que
 * muda no e2e é o endereço (`WA_BASE_URL`).
 */

/** minutosAtras é o início da espera; o `timestamp` da entrega é quem o define. */
function minutosAtras(minutos: number): Date {
  return new Date(Date.now() - minutos * 60_000);
}

type ConversaDoCaso = { email: string; telefone: string; nome: string; wamid: string };

/** abrirConversa entrega a mensagem, entra, abre a conversa do contato e assume a posse. */
async function abrirConversa(page: Page, request: APIRequestContext, caso: ConversaDoCaso): Promise<string> {
  await entregar(
    request,
    envelopeDeTexto({
      telefone: caso.telefone,
      nome: caso.nome,
      wamid: caso.wamid,
      texto: "Oi! Tenho uma dúvida sobre as turmas.",
      quando: minutosAtras(3),
    }),
  );
  await sessaoDeAdmin(page, caso.email);
  await page.getByRole("link", { name: caso.nome }).click();
  const id = page.url().split("/").pop() ?? "";
  await page.getByRole("button", { name: "Assumir conversa" }).click();
  await expect(page.getByText(/você está com a conversa/)).toBeVisible();
  return id;
}

/**
 * devolverAFila libera a conversa ao fim do caso. O caso do vazio (projeto `fila-vazia`) esvazia o
 * banco depois de todos, e uma conversa com dono responderia `409` no meio do esvaziamento.
 */
async function devolverAFila(page: Page, id: string): Promise<void> {
  const { status, corpo } = await chamarComASessao(page, "POST", `/api/v1/conversas/${id}/liberar`);
  expect(status, JSON.stringify(corpo)).toBe(200);
}

test("dentro da janela: texto livre, com o tempo restante visível", async ({ page, request }) => {
  const telefone = "+5511900000021";
  await limparProvedor(request, telefone);
  await controlarJanela(request, telefone, true);
  const id = await abrirConversa(page, request, {
    email: "admin-compositor-texto@escola.test",
    telefone,
    nome: "Gabi Torres",
    wamid: "wamid.comp.1",
  });

  // Dentro da janela o atendente escreve, e não escolhe template.
  await expect(page.getByLabel("Mensagem")).toBeVisible();
  await expect(page.getByLabel("Template")).toHaveCount(0);
  await expect(page.getByText(/A janela de mensagem livre fecha em/)).toBeVisible();

  await page.getByLabel("Mensagem").fill("Boa tarde, Gabi! Temos vaga sim.");
  await page.getByRole("button", { name: "Enviar" }).click();

  // A thread mostra a mensagem com autor e entrega, e o campo se limpa no aceite.
  const enviada = page.getByRole("listitem").filter({ hasText: "Temos vaga sim." });
  await expect(enviada).toContainText("admin-compositor-texto@escola.test");
  await expect(page.getByLabel("Mensagem")).toHaveValue("");

  // E o provedor a recebeu, com a credencial: o envio saiu de verdade.
  const recebidos = await enviadosNoProvedor(request, telefone);
  expect(recebidos).toHaveLength(1);
  expect(recebidos[0]).toMatchObject({
    destino: "+5511900000021",
    text: "Boa tarde, Gabi! Temos vaga sim.",
    credencialPresente: true,
    numeroPresente: true,
  });

  await devolverAFila(page, id);
});

test("fora da janela: só template, com categoria e custo antes de confirmar", async ({ page, request }) => {
  const telefone = "+5511900000022";
  await limparProvedor(request, telefone);
  await controlarJanela(request, telefone, false);
  const id = await abrirConversa(page, request, {
    email: "admin-compositor-template@escola.test",
    telefone,
    nome: "Heitor Lima",
    wamid: "wamid.comp.2",
  });

  // Fora da janela **não existe** campo de texto livre.
  await expect(page.getByLabel("Mensagem")).toHaveCount(0);
  await expect(page.getByLabel("Template")).toBeVisible();

  // O que o canal não deixa enviar aparece, e diz por quê — esconder faria procurar o que não existe.
  const promo = page.getByLabel("Template").locator("option", { hasText: "matricula_aberta" });
  await expect(promo).toBeDisabled();
  await expect(promo).toContainText("não aceitou receber ofertas");

  await page.getByLabel("Template").selectOption("retomar_visita");
  // Categoria e custo, antes de confirmar. O `\s` cobre o espaço não separável do `Intl`.
  await expect(page.getByText(/Utilidade · custo estimado R\$\s0,08/)).toBeVisible();
  await page.getByLabel("nome").fill("Heitor");
  await page.getByLabel("dia").fill("quinta");
  await page.getByRole("button", { name: "Enviar" }).click();

  // A thread guarda o texto aprovado, com as variáveis preenchidas — e é ela que diz que o envio
  // terminou, antes de a tela perguntar ao provedor.
  await expect(page.getByRole("listitem").filter({ hasText: "visita de quinta" })).toBeVisible();

  // E o template saiu pelo id do catálogo, com as variáveis.
  const recebidos = await enviadosNoProvedor(request, telefone);
  expect(recebidos).toHaveLength(1);
  expect(recebidos[0]).toMatchObject({ template: "tpl_visita", variables: { nome: "Heitor", dia: "quinta" } });

  await devolverAFila(page, id);
});

test("a janela que fecha durante a digitação troca o modo, sem perder o texto", async ({ page, request }) => {
  const telefone = "+5511900000023";
  await limparProvedor(request, telefone);
  await controlarJanela(request, telefone, true);
  const id = await abrirConversa(page, request, {
    email: "admin-compositor-janela@escola.test",
    telefone,
    nome: "Iara Mendes",
    wamid: "wamid.comp.3",
  });

  const texto = "Vou te explicar as turmas: terça e quinta às 9h.";
  await page.getByLabel("Mensagem").fill(texto);
  // A janela fecha **enquanto** ele digita: o provedor passa a dizer fechada, e o envio de texto é
  // recusado com `JANELA_FECHADA` antes de chegar ao provedor.
  await controlarJanela(request, telefone, false);

  // A troca de modo tem **dois caminhos**, e o produto não promete qual deles acontece:
  //
  //  - o clique chega antes da releitura da conversa, e é a recusa `JANELA_FECHADA` que invalida a
  //    conversa e troca o modo;
  //  - a releitura chega antes — o tempo real invalida a mesma chave (`conversa.posse` do assumir,
  //    `conversa.mensagem`) —, e a tela troca de modo **sozinha**, com o mesmo aviso, sem clique.
  //
  // Exigir o clique era exigir que o primeiro caminho vencesse sempre. A releitura é um `GET` que
  // pergunta a janela ao provedor, e ele pode estar em voo quando a janela fecha: sob carga ele
  // volta com a janela fechada e a tela troca de modo antes do clique. O botão, então, já não
  // aceita clique — sem template escolhido ele fica desabilitado —, e o caso morria esperando 30 s
  // por uma ação que a tela não tinha mais, com o aviso e o texto guardado já à vista.
  //
  // O envio continua sendo tentado, e o caso espera o **desfecho**, que é o mesmo nos dois caminhos
  // e é o que o título promete. Perder a corrida não é defeito: sem troca de modo pelo servidor, não
  // havia envio a fazer. O que o caso afirma abaixo vale nos dois caminhos — e é ele, e não o
  // clique, que diz se a tela cumpriu o que promete.
  const aviso = page.getByRole("alert").filter({ hasText: /A janela de (mensagem livre|24 horas) fechou/ });
  await Promise.all([
    // Se o clique sai, é a recusa do servidor que troca o modo. Se ele não sai, é porque a releitura
    // já trocou: o `catch` é a corrida perdida, e não uma falha engolida — o desfecho afirmado
    // abaixo é o mesmo, e o prazo curto existe para um clique que não vai acontecer não consumir o
    // tempo do caso.
    page.getByRole("button", { name: "Enviar" }).click({ timeout: 5_000 }).catch(() => undefined),
    expect(aviso).toBeVisible(),
  ]);

  // O modo trocou, a tela diz por quê — o aviso da troca, ou a recusa do servidor quando é ela quem
  // chega primeiro —, e o texto continua à vista, com a tela dizendo que o guardou.
  await expect(page.getByText(/Guardei o que você escreveu/)).toBeVisible();
  await expect(page.getByText(texto)).toBeVisible();
  await expect(page.getByLabel("Mensagem")).toHaveCount(0);
  await expect(page.getByLabel("Template")).toBeVisible();
  // Nada saiu: nem a thread ganhou a mensagem, nem o provedor a recebeu.
  await expect(page.getByRole("listitem").filter({ hasText: texto })).toHaveCount(0);
  expect(await enviadosNoProvedor(request, telefone)).toHaveLength(0);

  await devolverAFila(page, id);
});

test("cada envio aceito tem a sua chave: o segundo envio é outra mensagem", async ({ page, request }) => {
  const telefone = "+5511900000024";
  await limparProvedor(request, telefone);
  await controlarJanela(request, telefone, true);
  const id = await abrirConversa(page, request, {
    email: "admin-compositor-chave@escola.test",
    telefone,
    nome: "Joana Pires",
    wamid: "wamid.comp.4",
  });

  // O mesmo texto, duas vezes, de propósito: com a chave repetida o servidor entenderia a segunda
  // como repetição da primeira e **não** a mandaria.
  for (let vez = 0; vez < 2; vez++) {
    await page.getByLabel("Mensagem").fill("Temos vaga na turma de terça.");
    await page.getByRole("button", { name: "Enviar" }).click();
    await expect(page.getByLabel("Mensagem")).toHaveValue("");
  }

  const recebidos = await enviadosNoProvedor(request, telefone);
  expect(recebidos).toHaveLength(2);
  expect(recebidos[0]?.chaveDeIdempotencia).not.toBe(recebidos[1]?.chaveDeIdempotencia);
  await expect(page.getByRole("listitem").filter({ hasText: "Temos vaga na turma de terça." })).toHaveCount(2);

  await devolverAFila(page, id);
});
