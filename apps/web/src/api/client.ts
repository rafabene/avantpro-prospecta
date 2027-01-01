import createClient, { type Middleware } from "openapi-fetch";
import type { components, paths } from "./schema";

/**
 * Cliente tipado do contrato: URL, método e resposta saem de `schema.d.ts`, gerado de
 * `packages/contracts/openapi.yaml`. Nenhum caminho é digitado à mão aqui.
 *
 * `credentials: "include"` porque a sessão é cookie; em dev o Vite faz proxy de `/api` e
 * `/health`, em produção o binário serve tudo na mesma origem.
 */
const api = createClient<paths>({
  // URL absoluta da própria origem: em dev o Vite faz proxy, em produção o binário serve
  // tudo junto. Absoluta também deixa o cliente testável fora do navegador (Node não
  // resolve URL relativa).
  baseUrl: typeof window === "undefined" ? "http://localhost" : window.location.origin,
  credentials: "include",
});

export type Sessao = components["schemas"]["Me"];

/**
 * O synchronizer token vive na sessão, no servidor, e o front o reenvia em claro. O valor é
 * lido do cookie que a API escreve para isso — o `__Host-csrf` **não** é HttpOnly justamente
 * para o front poder lê-lo. Mutação autenticada sem este cabeçalho responde `403 INVALID_CSRF`.
 *
 * Leitura não passa por CSRF, e o login também não: ele é público, e contra login CSRF quem
 * protege é a conferência de `Origin`, que o navegador manda sozinho (ADR-018).
 */
const comCSRF: Middleware = {
  onRequest({ request }) {
    if (request.method !== "GET" && request.method !== "HEAD") {
      const token = lerCookie("__Host-csrf");
      if (token) {
        request.headers.set("X-CSRF-Token", token);
      }
    }
    return request;
  },
};
api.use(comCSRF);

/** lerCookie devolve o valor do cookie pelo nome, ou vazio. Fora do navegador (teste em Node) não há cookie. */
export function lerCookie(nome: string): string {
  if (typeof document === "undefined") {
    return "";
  }
  for (const parte of document.cookie.split(";")) {
    const [chave, ...resto] = parte.trim().split("=");
    if (chave === nome) {
      return decodeURIComponent(resto.join("="));
    }
  }
  return "";
}

export type HealthStatus = "ok" | "unavailable";

export async function checkHealth(): Promise<HealthStatus> {
  const { data, response } = await api.GET("/health/ready");
  if (!response.ok || !data) {
    return "unavailable";
  }
  return data.status === "ok" ? "ok" : "unavailable";
}

/** RelatorioDoCanal é o que o servidor sabe da conexão do número (ADR-019). */
export type RelatorioDoCanal = components["schemas"]["ChannelReport"];
export type EstadoDoCanal = RelatorioDoCanal["state"];

/**
 * estadoDoCanal pergunta o que o servidor sabe da conexão do número — é o que sustenta a faixa
 * "canal instável". `null` quando a pergunta não foi respondida: a faixa é sobre o **canal**, e
 * não sobre a nossa rede, então não saber não é motivo para alarme.
 */
export async function estadoDoCanal(): Promise<RelatorioDoCanal | null> {
  const resposta = await pedir(() => api.GET("/health/channel"));
  if (!resposta || !resposta.response.ok || !resposta.data) {
    return null;
  }
  return resposta.data;
}

/**
 * A **única** mensagem que não vem da API: falha de transporte (rede caída, timeout, processo
 * morto) não tem corpo de onde tirar texto. Ver `standards/frontend.md`, seção Mensagens.
 */
export const SEM_RESPOSTA = "Não foi possível falar com a API. Tente de novo em instantes.";

/** Um erro de campo, como a API o manda: onde (`field`) e o que dizer (`message`). */
export type ErroDeCampo = { field?: string; message?: string };

/**
 * O que a tela precisa de um erro da API. O `codigo` decide **comportamento**; o texto é
 * `mensagem` e `campos`, e vem do corpo — a tela não guarda cópia dele.
 */
export type Falha = { ok: false; codigo: string; mensagem: string; campos: ErroDeCampo[] };

/**
 * falhaDe lê o Problem que o cliente **já** desserializou. Ler a `Response` de novo não funciona
 * — o corpo é consumido uma vez só —, e o sintoma seria cruel: todo erro viraria genérico,
 * inclusive "muitas tentativas" e "senha inválida".
 */
export function falhaDe(error: unknown): Falha {
  const p = (error ?? {}) as { code?: string; detail?: string; errors?: ErroDeCampo[] };
  return {
    ok: false,
    codigo: typeof p.code === "string" ? p.code : "INTERNAL",
    mensagem: typeof p.detail === "string" ? p.detail : "",
    campos: Array.isArray(p.errors) ? p.errors : [],
  };
}

/** falhaSemResposta é o caso sem corpo: o texto e o código são nossos, e só existem aqui. */
function falhaSemResposta(): Falha {
  return { ok: false, codigo: "SEM_RESPOSTA", mensagem: SEM_RESPOSTA, campos: [] };
}

/** pedir troca a rejeição de transporte por `undefined`: sem resposta, não há `detail`. */
async function pedir<T>(chamada: () => Promise<T>): Promise<T | undefined> {
  try {
    return await chamada();
  } catch {
    return undefined;
  }
}

/**
 * quemSouEu pergunta quem está na sessão. `null` para `401` porque "sem sessão" é **estado**,
 * e não falha: é o que a guarda de rota lê para decidir entre a tela e o login.
 */
export async function quemSouEu(): Promise<Sessao | null> {
  const resposta = await pedir(() => api.GET("/api/v1/users/me"));
  if (!resposta) {
    throw new Error(SEM_RESPOSTA);
  }
  const { data, error, response } = resposta;
  if (response.status === 401) {
    return null;
  }
  if (!response.ok || !data) {
    throw new Error(falhaDe(error).mensagem || SEM_RESPOSTA);
  }
  return data;
}

/** entrar cria a sessão. Em falha, o texto vem do corpo — a tela só o mostra. */
export async function entrar(email: string, password: string): Promise<{ ok: true } | Falha> {
  const resposta = await pedir(() => api.POST("/api/v1/login", { body: { email, password } }));
  if (!resposta) {
    return falhaSemResposta();
  }
  if (resposta.response.ok) {
    return { ok: true as const };
  }
  return falhaDe(resposta.error);
}

export async function sair(): Promise<void> {
  await api.DELETE("/api/v1/logout");
}

/** Um usuário do sistema, como a administração o lê (nunca hash de senha nem token). */
export type Usuario = components["schemas"]["UserSummary"];
/** Uma linha da trilha de auditoria. */
export type EventoDaTrilha = components["schemas"]["AuditEntry"];
/** Os três papéis fixos (ADR-018). */
export type Papel = components["schemas"]["Role"];

/**
 * ErroDaApi é o erro de **leitura**: a mensagem para mostrar, e o `codigo` do Problem, que decide
 * o comportamento da tela (a recusa de papel, o retry). Sem o código, a única saída seria comparar
 * texto — e o texto é curado, não contrato.
 */
export class ErroDaApi extends Error {
  readonly codigo: string;
  constructor(codigo: string, mensagem: string) {
    super(mensagem);
    this.name = "ErroDaApi";
    this.codigo = codigo;
  }
}

/** Cambaleia a leitura do corpo para um `throw` com o texto da API, ou o genérico de transporte. */
async function ler<T>(chamada: () => Promise<{ data?: T; error?: unknown; response: Response }>): Promise<T> {
  const resposta = await pedir(chamada);
  if (!resposta) {
    throw new ErroDaApi("SEM_RESPOSTA", SEM_RESPOSTA);
  }
  if (!resposta.response.ok || resposta.data === undefined) {
    const falha = falhaDe(resposta.error);
    throw new ErroDaApi(falha.codigo, falha.mensagem || SEM_RESPOSTA);
  }
  return resposta.data;
}

/**
 * Quantos usuários a lista pede por página. A ordem é o e-mail, e a página é o que a tela mostra —
 * quem tem mais de vinte pessoas precisa alcançar as demais.
 */
const USUARIOS_POR_PAGINA = 20;

/** A página da administração, o total do filtro e o cursor da próxima — nulo na última. */
export type PaginaDeUsuarios = { usuarios: Usuario[]; total: number; proximo: string | null };

/**
 * listarUsuarios lê a lista da administração: a página pedida pelo cursor, o recorte e o total.
 * Sem `apos`, a primeira página. O cursor é **chave** (o e-mail), e não deslocamento: usuário
 * criado no meio não pula nem repete linha.
 */
export async function listarUsuarios(
  filtro: { role?: Papel; ativo?: boolean } = {},
  apos?: string | null,
): Promise<PaginaDeUsuarios> {
  const corpo = await ler(() =>
    api.GET("/api/v1/users", {
      params: { query: { ...filtro, apos: apos ?? undefined, per_page: USUARIOS_POR_PAGINA } },
    }),
  );
  return { usuarios: corpo.data, total: corpo.meta.total, proximo: corpo.meta.proximo };
}

/**
 * listarTodosOsUsuarios lê **todas** as páginas, seguindo o cursor até ele vir nulo. É o que o
 * filtro por ator da trilha precisa: ele oferece todos, e não os vinte primeiros — quem ficasse
 * de fora não teria como ser filtrado, e a trilha é justamente a ferramenta de auditoria.
 *
 * O teto de páginas existe para não girar sem fim se o cursor não secar; passar dele é anomalia,
 * e o filtro fica com o que já leu.
 */
export async function listarTodosOsUsuarios(filtro: { role?: Papel; ativo?: boolean } = {}): Promise<Usuario[]> {
  const todos: Usuario[] = [];
  let apos: string | null = null;
  for (let pagina = 1; pagina <= 20; pagina++) {
    const { usuarios, proximo } = await listarUsuarios(filtro, apos);
    todos.push(...usuarios);
    if (usuarios.length === 0 || !proximo) {
      break;
    }
    apos = proximo;
  }
  return todos;
}

/**
 * criarUsuario devolve a senha temporária **uma vez**: ela não é recuperável depois, e a tela
 * precisa mostrá-la antes de deixar o admin seguir.
 */
export async function criarUsuario(email: string, role: Papel): Promise<{ ok: true; senhaTemporaria: string } | Falha> {
  const resposta = await pedir(() => api.POST("/api/v1/users", { body: { email, role } }));
  if (!resposta) {
    return falhaSemResposta();
  }
  if (!resposta.response.ok || !resposta.data) {
    return falhaDe(resposta.error);
  }
  return { ok: true as const, senhaTemporaria: resposta.data.temporary_password };
}

/** atualizarUsuario muda papel e/ou situação. Desativar revoga as sessões do usuário. */
export async function atualizarUsuario(
  id: string,
  mudanca: { role?: Papel; active?: boolean },
): Promise<{ ok: true; usuario: Usuario } | Falha> {
  const resposta = await pedir(() => api.PATCH("/api/v1/users/{id}", { params: { path: { id } }, body: mudanca }));
  if (!resposta) {
    return falhaSemResposta();
  }
  if (!resposta.response.ok || !resposta.data) {
    return falhaDe(resposta.error);
  }
  return { ok: true as const, usuario: resposta.data };
}

/**
 * redefinirSenha gera nova senha temporária para outra pessoa e derruba as sessões dela. Como na
 * criação, a senha volta **uma vez**: é o admin quem a entrega.
 */
export async function redefinirSenha(id: string): Promise<{ ok: true; senhaTemporaria: string } | Falha> {
  const resposta = await pedir(() => api.POST("/api/v1/users/{id}/password", { params: { path: { id } } }));
  if (!resposta) {
    return falhaSemResposta();
  }
  if (!resposta.response.ok || !resposta.data) {
    return falhaDe(resposta.error);
  }
  return { ok: true as const, senhaTemporaria: resposta.data.temporary_password };
}

/**
 * Quantos registros a trilha pede por página. A ordem é do mais recente para o mais antigo, e o
 * cursor diz se há mais atrás — a tela não pode esconder o que passou da primeira página.
 */
const EVENTOS_POR_PAGINA = 20;

/** A página da trilha, o total do filtro e o cursor da próxima — nulo na última. */
export type PaginaDaTrilha = { eventos: EventoDaTrilha[]; total: number; proximo: string | null };

/**
 * listarAuditoria lê a trilha, do mais recente ao mais antigo, com filtro por ator e ação. Sem
 * `apos`, a primeira página. O cursor é a **chave** (instante e id), e não deslocamento: linha
 * nova no meio não pula nem repete.
 */
export async function listarAuditoria(
  filtro: { ator_id?: string; acao?: string } = {},
  apos?: string | null,
): Promise<PaginaDaTrilha> {
  const corpo = await ler(() =>
    api.GET("/api/v1/auditoria", {
      params: { query: { ...filtro, apos: apos ?? undefined, per_page: EVENTOS_POR_PAGINA } },
    }),
  );
  return { eventos: corpo.data, total: corpo.meta.total, proximo: corpo.meta.proximo };
}

/** Um item do que o sistema espera de alguém, derivado e pronto: tipo, ação e a conversa que resolve. */
export type Pendencia = components["schemas"]["Pendencia"];

/**
 * Quantos itens a lista de pendências pede por página. A ordem é do servidor — maior espera útil
 * primeiro —, e a tela pede a seguinte quando o atendente alcança o fim da primeira.
 */
const PENDENCIAS_POR_PAGINA = 20;

/** A página de pendências, o total do filtro e o cursor da próxima — nulo na última. */
export type PaginaDePendencias = { pendencias: Pendencia[]; total: number; proximo: string | null };

/**
 * listarPendencias lê o que o sistema espera de alguém, da maior espera útil primeiro. Sem `apos`, a
 * primeira página. O cursor é a **chave** (aguardando_desde e id), e não deslocamento: conversa nova
 * no meio não pula nem repete linha. O item vem pronto — a tela **formata e linka**, e não recalcula
 * o SLA: o relógio útil depende de fuso, almoço e fim de semana, e acertá-lo no navegador é
 * impossível.
 */
export async function listarPendencias(apos?: string | null): Promise<PaginaDePendencias> {
  const corpo = await ler(() =>
    api.GET("/api/v1/pendencias", {
      params: { query: { apos: apos ?? undefined, per_page: PENDENCIAS_POR_PAGINA } },
    }),
  );
  return { pendencias: corpo.data, total: corpo.meta.total, proximo: corpo.meta.proximo };
}

/** A política da escola (#228): o horário de atendimento e o SLA, editáveis (só o admin). */
export type PoliticaDeAtendimento = components["schemas"]["PoliticaDeAtendimento"];
export type FaixaDeAtendimento = components["schemas"]["FaixaDeAtendimento"];

/**
 * lerPoliticaDeAtendimento lê a política da escola. O valor é lido a cada requisição no servidor, e
 * o SLA e o horário alimentam o "está aberto?" e a espera útil (ADR-005) sem restart.
 */
export async function lerPoliticaDeAtendimento(): Promise<PoliticaDeAtendimento> {
  return ler(() => api.GET("/api/v1/politica-de-atendimento"));
}

/**
 * salvarPoliticaDeAtendimento substitui a política inteira — o `PUT` do conjunto, e não operações
 * por faixa. A falha traz o `detail` e os `campos`: o `422` do expediente inválido diz qual faixa
 * (`faixas[i].fim`) e por quê, e o `400` do SLA inválido aponta `sla_minutos`.
 */
export async function salvarPoliticaDeAtendimento(
  politica: PoliticaDeAtendimento,
): Promise<{ ok: true; politica: PoliticaDeAtendimento } | Falha> {
  const resposta = await pedir(() => api.PUT("/api/v1/politica-de-atendimento", { body: politica }));
  if (!resposta) {
    return falhaSemResposta();
  }
  if (!resposta.response.ok || !resposta.data) {
    return falhaDe(resposta.error);
  }
  return { ok: true as const, politica: resposta.data };
}

/**
 * O roteiro da escola como dado (ADR-024), editado no lugar pela tela do Playbook (#101). A leitura é
 * **única** — não há id —, e a escrita é o `PUT` do conjunto: a tela edita o playbook inteiro e o
 * envia de uma vez. `404` é estado, e não falha: a escola nunca o configurou.
 */
export type Playbook = components["schemas"]["Playbook"];
/** Uma pergunta de qualificação na sua posição do fluxo linear (ADR-024, regra 4). */
export type PerguntaDoPlaybook = components["schemas"]["Pergunta"];
/** Uma alternativa da pergunta fechada de **lista fixa**; o `escolha_id` é a chave do fluxo. */
export type AlternativaDaPergunta = components["schemas"]["OpcaoPergunta"];
/** Um texto do playbook com a categoria de envio (ADR-024, regra 7). */
export type MensagemDoPlaybook = components["schemas"]["MensagemDoPlaybook"];
/** Um dado da escola endereçado pelo marcador que um texto usa (ADR-024, regra 8). */
export type TextoDaEscola = components["schemas"]["TextoDaEscola"];
/** O tipo de resposta da pergunta (ADR-024, regra 5). A fechada traz alternativas, a aberta não. */
export type TipoDeResposta = PerguntaDoPlaybook["tipo_resposta"];
/** De onde vêm as alternativas da pergunta fechada: a lista fixa (editável) ou um derivado do sistema. */
export type FonteDeAlternativas = NonNullable<PerguntaDoPlaybook["fonte_alternativas"]>;
/** A categoria do envio, que decide custo e risco no provedor (ADR-024, regra 7). */
export type CategoriaDeEnvio = components["schemas"]["CategoriaDoEnvio"];
/** Um marcador do conjunto **fechado** que a escola escreve — vocabulário do produto, ela não o edita. */
export type MarcadorDaEscola = TextoDaEscola["marcador"];

/**
 * lerPlaybook lê o playbook da escola. O `404` chega como `ErroDaApi` de código `NOT_FOUND`, e é a
 * tela que o traduz em "configure o playbook": não existe roteiro, e não é falha.
 */
export async function lerPlaybook(): Promise<Playbook> {
  return ler(() => api.GET("/api/v1/playbook"));
}

/**
 * salvarPlaybook substitui o playbook inteiro — o `PUT` do conjunto, e não edições por item. A falha
 * traz o `detail` e os `campos`: o `422` do roteiro inválido diz qual parte e qual campo
 * (`mensagens[0].categoria`, `perguntas[2].alternativas[1].escolha_id`) e por quê.
 */
export async function salvarPlaybook(playbook: Playbook): Promise<{ ok: true; playbook: Playbook } | Falha> {
  const resposta = await pedir(() => api.PUT("/api/v1/playbook", { body: playbook }));
  if (!resposta) {
    return falhaSemResposta();
  }
  if (!resposta.response.ok || !resposta.data) {
    return falhaDe(resposta.error);
  }
  return { ok: true as const, playbook: resposta.data };
}

/** Uma conversa da inbox, como a lista a devolve: o contato e a posse vêm resolvidos. */
export type Conversa = components["schemas"]["Conversa"];
/** Os quatro estados da conversa (ADR-005). */
export type EstadoDaConversa = Conversa["estado"];

/**
 * Quantas conversas a fila pede por página. A ordem é por tempo de espera, então a primeira página
 * é a mais urgente; a tela pede a seguinte quando o atendente alcança o fim dela.
 */
const CONVERSAS_POR_PAGINA = 50;

/** A página da fila com o total, que diz se ainda há conversas atrás. */
export type PaginaDaFila = { conversas: Conversa[]; total: number };

/**
 * listarConversas lê a fila da inbox. A ordem é do servidor — tempo de espera, não chegada da
 * mensagem —, e a tela não reordena: duas ordens para a mesma fila é como elas passam a divergir.
 */
export async function listarConversas(pagina = 1): Promise<PaginaDaFila> {
  const corpo = await ler(() =>
    api.GET("/api/v1/conversas", { params: { query: { page: pagina, per_page: CONVERSAS_POR_PAGINA } } }),
  );
  return { conversas: corpo.data, total: corpo.meta.total };
}

/** A conversa com a janela de 24h: é o que a tela da conversa lê para saber se o texto livre sai. */
export type ConversaDetalhe = components["schemas"]["ConversaDetalhe"];
/** Uma mensagem da thread, com direção, origem, autor e o estado da edição. */
export type Mensagem = components["schemas"]["Mensagem"];
/** De onde saiu a mensagem nossa: o app do atendente, ou a nossa API (o bot incluído). */
export type OrigemDaMensagem = components["schemas"]["OrigemDaMensagem"];
/** A entrega da mensagem nossa: pendente até a primeira entrega do canal. */
export type StatusDaMensagem = components["schemas"]["StatusDaMensagem"];
/** O marcador do anexo; o conteúdo não vem pela API (ADR-017). */
export type MidiaDaMensagem = components["schemas"]["MidiaDaMensagem"];

/** A página da thread e o cursor da anterior, nulo no começo da conversa. */
export type PaginaDaThread = { mensagens: Mensagem[]; anterior: string | null };

/** lerConversa abre a conversa com a janela de mensagem livre (ADR-017). */
export async function lerConversa(id: string): Promise<ConversaDetalhe> {
  return ler(() => api.GET("/api/v1/conversas/{id}", { params: { path: { id } } }));
}

/**
 * listarMensagens lê uma página da thread. Sem `antes`, as mais recentes; com o cursor que a página
 * anterior devolveu, as anteriores a ela. O cursor é **chave**, e não deslocamento: mensagem
 * chegando no meio não repete nem pula nada.
 */
export async function listarMensagens(id: string, antes?: string): Promise<PaginaDaThread> {
  const corpo = await ler(() =>
    api.GET("/api/v1/conversas/{id}/mensagens", { params: { path: { id }, query: { antes } } }),
  );
  return { mensagens: corpo.data, anterior: corpo.meta.anterior };
}

/** O resultado de uma ação de posse: a conversa como o servidor a devolveu, ou a recusa. */
export type ResultadoDaPosse = { ok: true; conversa: Conversa } | Falha;

/** As quatro rotas da posse: mesma resposta, mesmas recusas (ADR-005). */
type RotaDaPosse =
  | "/api/v1/conversas/{id}/assumir"
  | "/api/v1/conversas/{id}/heartbeat"
  | "/api/v1/conversas/{id}/liberar"
  | "/api/v1/conversas/{id}/encerrar";

/**
 * acaoDaPosse é a chamada das quatro. A recusa chega como `409` com o código
 * (`POSSE_DE_OUTRO`, `SEM_POSSE`, `CONVERSA_ENCERRADA`) e o texto do corpo, que já diz quem
 * chegou antes — a tela mostra esse texto, e não uma cópia dele.
 */
async function acaoDaPosse(rota: RotaDaPosse, id: string): Promise<ResultadoDaPosse> {
  const resposta = await pedir(() => api.POST(rota, { params: { path: { id } } }));
  if (!resposta) {
    return falhaSemResposta();
  }
  if (!resposta.response.ok || !resposta.data) {
    return falhaDe(resposta.error);
  }
  return { ok: true as const, conversa: resposta.data };
}

/** assumirConversa toma a posse da conversa para quem está na sessão. */
export function assumirConversa(id: string): Promise<ResultadoDaPosse> {
  return acaoDaPosse("/api/v1/conversas/{id}/assumir", id);
}

/** renovarPosse é o heartbeat da tela aberta: estende o prazo sem nova linha na trilha. */
export function renovarPosse(id: string): Promise<ResultadoDaPosse> {
  return acaoDaPosse("/api/v1/conversas/{id}/heartbeat", id);
}

/** liberarConversa devolve a conversa à fila sem perder o lugar na espera. */
export function liberarConversa(id: string): Promise<ResultadoDaPosse> {
  return acaoDaPosse("/api/v1/conversas/{id}/liberar", id);
}

/** encerrarConversa fecha a conversa que o dono resolveu; nada é apagado. */
export function encerrarConversa(id: string): Promise<ResultadoDaPosse> {
  return acaoDaPosse("/api/v1/conversas/{id}/encerrar", id);
}

/** Um template do catálogo do canal, com o que a escolha precisa: texto, variáveis, custo. */
export type TemplateDoCatalogo = components["schemas"]["Template"];
/** A categoria do template, que decide o custo (ADR-001). */
export type CategoriaDeTemplate = components["schemas"]["CategoriaDeTemplate"];

/**
 * catalogoDeTemplates lê o catálogo do canal: só o que ele aceita enviar, com o preço estimado da
 * categoria. É ele que o compositor oferece fora da janela de mensagem livre.
 */
export async function catalogoDeTemplates(): Promise<TemplateDoCatalogo[]> {
  const corpo = await ler(() => api.GET("/api/v1/templates"));
  return corpo.data;
}

/** O pedido de envio: texto livre **ou** template, nunca os dois. */
export type PedidoDeEnvio =
  | { texto: string }
  | { template: { nome: string; variaveis: Record<string, string> } };

/**
 * enviarMensagem manda a mensagem pelo dono da conversa. A `chave` é a `Idempotency-Key` do
 * contrato: a mesma chave com o mesmo pedido devolve a mesma mensagem, sem enviar de novo — é o que
 * faz o duplo clique não virar duas mensagens, e é por isso que a tela a guarda entre tentativas.
 */
export async function enviarMensagem(
  conversaId: string,
  pedido: PedidoDeEnvio,
  chave: string,
): Promise<{ ok: true; mensagem: Mensagem } | Falha> {
  const resposta = await pedir(() =>
    api.POST("/api/v1/conversas/{id}/mensagens", {
      params: { path: { id: conversaId }, header: { "Idempotency-Key": chave } },
      body: pedido,
    }),
  );
  if (!resposta) {
    return falhaSemResposta();
  }
  if (!resposta.response.ok || !resposta.data) {
    return falhaDe(resposta.error);
  }
  return { ok: true as const, mensagem: resposta.data };
}

/** trocarSenha devolve a falha com o texto do corpo, como o login. */
export async function trocarSenha(
  current_password: string,
  password: string,
): Promise<{ ok: true } | Falha> {
  const resposta = await pedir(() =>
    api.PUT("/api/v1/users/me/password", { body: { current_password, password } }),
  );
  if (!resposta) {
    return falhaSemResposta();
  }
  if (resposta.response.ok) {
    return { ok: true as const };
  }
  return falhaDe(resposta.error);
}
