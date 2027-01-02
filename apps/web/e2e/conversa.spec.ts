import { expect, test } from "@playwright/test";
import { entregar, envelopeDeEco, envelopeDeTexto, enviadosNoProvedor } from "./canal";
import { chamarComASessao, sessaoDeAdmin } from "./usuario";

/**
 * A tela da conversa (F0.4): onde o atendente lê a thread e toma a posse.
 *
 * Cada caso traz a própria conversa pelo webhook assinado e usa telefone próprio — o banco é
 * compartilhado, e a asserção não pode depender do que outro caso deixou.
 *
 * O TTL da posse é curto **de propósito** no ambiente do e2e (`playwright.config.ts`): é o que
 * permite provar a expiração pelo tempo, que é o critério, sem esperar os 2 minutos de produção.
 */
// Os casos daqui rodam **em paralelo entre si**: cada um tem conversa e usuário próprios. O da posse
// espera o TTL de verdade, e em série ele ficava por último, segurando a suíte sozinho.
test.describe.configure({ mode: "parallel" });

/** minutosAtras é o início da espera; o `timestamp` da entrega é quem o define. */
function minutosAtras(minutos: number): Date {
  return new Date(Date.now() - minutos * 60_000);
}

test("o histórico mostra as duas direções e a origem de cada uma", async ({ page, request }) => {
  const telefone = "+5511900000011";
  // A conversa começa com o contato escrevendo, e o atendente responde pelo celular — as duas
  // direções, e a origem `app` que separa "respondeu pelo WhatsApp" de "respondeu por aqui".
  await entregar(
    request,
    envelopeDeTexto({
      telefone,
      nome: "Carla Souza",
      wamid: "wamid.hist.1",
      texto: "Bom dia! Ainda tem vaga na turma de terça?",
      quando: minutosAtras(4),
    }),
  );
  await entregar(
    request,
    envelopeDeEco({ telefone, wamid: "wamid.hist.2", texto: "Bom dia! Temos, sim.", quando: minutosAtras(3) }),
  );

  await sessaoDeAdmin(page, "admin-historico@escola.test");
  await page.getByRole("link", { name: "Carla Souza" }).click();

  // A entrada é do contato, e não tem status: o status é da entrega **nossa**.
  const daCarla = page.getByRole("listitem").filter({ hasText: "Ainda tem vaga" });
  await expect(daCarla).toContainText("Carla Souza");

  // A saída pelo app não tem autor na nossa equipe: quem escreveu foi o atendente no celular.
  const doApp = page.getByRole("listitem").filter({ hasText: "Temos, sim." });
  await expect(doApp).toContainText("pelo app do WhatsApp");
  await expect(doApp).not.toContainText("Entregue");
});

test("só um atendente assume, e o outro vê quem chegou antes e não consegue enviar", async ({
  page,
  browser,
  request,
}) => {
  const telefone = "+5511900000012";
  await entregar(
    request,
    envelopeDeTexto({
      telefone,
      nome: "Diego Reis",
      wamid: "wamid.posse.1",
      texto: "Oi! Consigo visitar a escola amanhã?",
      quando: minutosAtras(2),
    }),
  );

  await sessaoDeAdmin(page, "admin-conversa-a@escola.test");
  await page.getByRole("link", { name: "Diego Reis" }).click();
  const daConversa = page.url();

  // Sem dono, o compositor está fora do ar **com o motivo**: quem responde é quem tem a posse.
  await expect(page.getByText("Assuma a conversa para responder.")).toBeVisible();
  await expect(page.getByLabel("Mensagem")).toHaveCount(0);

  // O segundo atendente entra **antes** de a posse ser tomada, e vai vê-la chegar.
  const outro = await browser.newContext({ baseURL: test.info().project.use.baseURL });
  const segunda = await outro.newPage();
  await sessaoDeAdmin(segunda, "admin-conversa-b@escola.test");
  await segunda.goto(daConversa);

  await page.getByRole("button", { name: "Assumir conversa" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Você assumiu a conversa." })).toBeVisible();
  await expect(page.getByText(/você está com a conversa/)).toBeVisible();

  // O outro vê **quem** chegou antes, e o compositor dele diz por que está fora do ar.
  await segunda.reload();
  await expect(segunda.getByText(/assumida por admin-conversa-a@escola\.test/)).toBeVisible();
  await expect(segunda.getByLabel("Mensagem")).toHaveCount(0);
  await expect(
    segunda.getByText("Assumida por admin-conversa-a@escola.test: quem responde é quem tem a posse."),
  ).toBeVisible();

  // Tentar assumir é permitido: o `409` diz quem chegou antes, e a tela não quebra — ela relê a
  // conversa e segue mostrando a posse de quem a tem.
  await segunda.getByRole("button", { name: "Assumir conversa" }).click();
  await expect(
    segunda.getByRole("status").filter({ hasText: "admin-conversa-a@escola.test já está com esta conversa." }),
  ).toBeVisible();
  await expect(segunda.getByText(/assumida por admin-conversa-a@escola\.test/)).toBeVisible();

  // O outro **não consegue enviar**: a tela não lhe dá o campo, e quem decide de verdade é o
  // servidor — a tentativa de envio responde `409` dizendo quem chegou antes. A recusa acontece
  // antes de o canal ser chamado, então nada entrou na thread nem chegou ao provedor.
  const id = daConversa.split("/").pop() ?? "";
  const recusa = await chamarComASessao(
    segunda,
    "POST",
    `/api/v1/conversas/${id}/mensagens`,
    { texto: "Consigo, sim! Passo aí amanhã." },
    { "Idempotency-Key": "chave-do-segundo-atendente-no-e2e" },
  );
  expect(recusa.status, JSON.stringify(recusa.corpo)).toBe(409);
  expect((recusa.corpo as { code: string }).code).toBe("POSSE_DE_OUTRO");
  // O número é só deste caso, e nenhum envio saiu para ele: a lista começa e termina vazia.
  expect(await enviadosNoProvedor(request, telefone)).toHaveLength(0);

  // Liberar devolve à fila sem perder o lugar: o outro passa a poder assumir.
  await page.getByRole("button", { name: "Liberar" }).click();
  await expect(page.getByRole("status").filter({ hasText: "A conversa voltou para a fila." })).toBeVisible();
  await segunda.reload();
  await expect(segunda.getByText(/ninguém assumiu ainda: ela está na fila/)).toBeVisible();
  await expect(segunda.getByRole("button", { name: "Assumir conversa" })).toBeEnabled();

  await outro.close();
});

test("encerrar tira a conversa do atendimento e do alcance da resposta", async ({ page, request }) => {
  const telefone = "+5511900000013";
  await entregar(
    request,
    envelopeDeTexto({
      telefone,
      nome: "Elisa Prado",
      wamid: "wamid.encerra.1",
      texto: "Só passando para agradecer!",
      quando: minutosAtras(1),
    }),
  );

  await sessaoDeAdmin(page, "admin-encerra@escola.test");
  await page.getByRole("link", { name: "Elisa Prado" }).click();
  await page.getByRole("button", { name: "Assumir conversa" }).click();
  await expect(page.getByText(/você está com a conversa/)).toBeVisible();

  // Encerrar é ato definitivo: pede confirmação, e a confirmação diz o efeito.
  await page.getByRole("button", { name: "Encerrar" }).click();
  await expect(page.getByText(/as mensagens ficam no histórico/)).toBeVisible();
  await page.getByRole("button", { name: "Confirmar encerramento" }).click();

  await expect(page.getByRole("status").filter({ hasText: "Conversa encerrada." })).toBeVisible();
  await expect(page.getByText(/encerrada: ela saiu da fila/)).toBeVisible();
  await expect(page.getByText("A conversa está encerrada; nada mais sai por aqui.")).toBeVisible();
  // Encerrada, ninguém age: nem liberar, nem encerrar de novo.
  await expect(page.getByRole("button", { name: "Liberar" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Encerrar" })).toHaveCount(0);

  // E ela sai da fila.
  await page.getByRole("link", { name: "Voltar para a fila" }).click();
  await expect(page.getByRole("link", { name: "Elisa Prado" })).toHaveCount(0);
});

test("a posse só expira quando ninguém renova: a aba aberta a mantém, a fechada a perde", async ({
  page,
  browser,
  request,
}) => {
  // O caso espera o TTL de verdade, duas vezes: o prazo do arquivo não cabe nele.
  test.setTimeout(60_000);

  const telefone = "+5511900000014";
  await entregar(
    request,
    envelopeDeTexto({
      telefone,
      nome: "Fábio Nunes",
      wamid: "wamid.ttl.1",
      texto: "Alguém pode me ajudar?",
      quando: minutosAtras(2),
    }),
  );

  // A **aba de quem assume** é própria: fechá-la é fechar a aba, e não a sessão de quem observa.
  const abaDeQuemAssume = await browser.newContext({ baseURL: test.info().project.use.baseURL });
  const deQuemAssume = await abaDeQuemAssume.newPage();
  await sessaoDeAdmin(deQuemAssume, "admin-posse@escola.test");
  await deQuemAssume.getByRole("link", { name: "Fábio Nunes" }).click();
  const daConversa = deQuemAssume.url();
  const id = daConversa.split("/").pop() ?? "";

  // O heartbeat é do front, e a espera pela requisição é a prova de que a tela o manda — sem
  // esperar o prazo passar para descobrir.
  const batida = deQuemAssume.waitForRequest(
    (pedido) => pedido.method() === "POST" && pedido.url().includes(`/conversas/${id}/heartbeat`),
    // O heartbeat sai em um quarto do TTL (~1 s aqui): dez segundos são folga, e o teto é o que faz
    // um heartbeat quebrado falhar rápido, com esta linha no relatório.
    { timeout: 10_000 },
  );
  await deQuemAssume.getByRole("button", { name: "Assumir conversa" }).click();
  await expect(deQuemAssume.getByText(/você está com a conversa/)).toBeVisible();
  await batida;

  // O observador lê a posse **do servidor**: o que a aba de quem assumiu acha da própria posse
  // não prova nada, e é justamente o que se quer pôr à prova.
  await sessaoDeAdmin(page, "admin-observa-posse@escola.test");
  await page.goto(daConversa);
  await expect(page.getByText(/assumida por admin-posse@escola\.test/)).toBeVisible();

  // Espera **maior** que o TTL (5 s): com a aba aberta, o heartbeat renovou a posse no meio do
  // caminho — sem ele, ela teria vencido e a varredura já teria devolvido a conversa à fila.
  await page.waitForTimeout(6_500);
  await page.reload();
  await expect(page.getByText(/assumida por admin-posse@escola\.test/)).toBeVisible();

  // A aba fecha e ninguém renova: a posse vence pelo TTL, e a varredura devolve a conversa à fila.
  // A espera é do **servidor** — a tela não tem tempo real ainda (#82) —, e é por isso que ela
  // pergunta pelo estado, em vez de recarregar a página a cada tentativa.
  await deQuemAssume.close();
  await abaDeQuemAssume.close();
  await expect(async () => {
    const { corpo } = await chamarComASessao(page, "GET", `/api/v1/conversas/${id}`);
    expect((corpo as { estado: string }).estado).toBe("aguardando_humano");
  }).toPass({ timeout: 20_000, intervals: [400] });

  await page.reload();
  await expect(page.getByText(/ninguém assumiu ainda: ela está na fila/)).toBeVisible();
  await page.getByRole("button", { name: "Assumir conversa" }).click();
  await expect(page.getByText(/você está com a conversa/)).toBeVisible();

  // A conversa fica **encerrada**: nenhum caso deixa conversa aberta na posse de alguém, e o caso
  // do vazio da fila (projeto `fila-vazia`) conta com isso para esvaziar o banco.
  await page.getByRole("button", { name: "Encerrar" }).click();
  await page.getByRole("button", { name: "Confirmar encerramento" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Conversa encerrada." })).toBeVisible();
});
