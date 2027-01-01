import type {
  CategoriaDeEnvio,
  CategoriaDeTemplate,
  EstadoDaConversa,
  FonteDeAlternativas,
  MarcadorDaEscola,
  Mensagem,
  MidiaDaMensagem,
  OrigemDaMensagem,
  Papel,
  Pendencia,
  StatusDaMensagem,
  TipoDeResposta,
} from "../api/client";

/**
 * O fuso do negócio (padrão de tempo e fuso): data de tela é a data da escola, não a do
 * navegador de quem lê. Vira configuração do front quando o produto expuser o fuso; aqui ele
 * é a constante do único cliente do piloto.
 */
export const FUSO_DA_ESCOLA = "America/Sao_Paulo";

/** Rótulo de cada papel (ADR-018). Nunca exibir o valor cru (`atendente`). */
export const ROTULO_DO_PAPEL: Record<Papel, string> = {
  admin: "Administrador",
  atendente: "Atendente",
  professora: "Professora",
};

export const PAPEIS: Papel[] = ["admin", "atendente", "professora"];

/** Rótulo de cada estado da conversa (ADR-005). Nunca exibir o valor cru (`aguardando_humano`). */
export const ROTULO_DO_ESTADO: Record<EstadoDaConversa, string> = {
  bot: "Com o bot",
  aguardando_humano: "Aguardando atendimento",
  humano: "Em atendimento",
  encerrada: "Encerrada",
};

// `always` de propósito: na coluna da fila, "há 2 dias" diz o que "anteontem" não diz — há quanto
// tempo alguém espera —, e a mesma forma vale para minutos e horas.
const RELATIVO = new Intl.RelativeTimeFormat("pt-BR", { numeric: "always" });

/**
 * esperaDesde diz há quanto tempo a conversa espera, para a fila mostrar o SLA correndo. É data
 * **relativa**, e só a lista a usa — o detalhe mostra data absoluta. O maior período cabível é o
 * escolhido: "há 2 horas" diz mais que "há 130 minutos", e o valor sai do fuso do negócio porque
 * o que se mede é uma diferença, não um instante.
 */
export function esperaDesde(desde: string | null | undefined, agora: Date = new Date()): string {
  if (!desde) {
    return "—";
  }
  const minutos = Math.floor((agora.getTime() - new Date(desde).getTime()) / 60_000);
  if (minutos < 1) {
    return "agora";
  }
  if (minutos < 60) {
    return RELATIVO.format(-minutos, "minute");
  }
  const horas = Math.floor(minutos / 60);
  if (horas < 24) {
    return RELATIVO.format(-horas, "hour");
  }
  return RELATIVO.format(-Math.floor(horas / 24), "day");
}

/**
 * Rótulo de cada ação da trilha. O valor cru (`user_created`) nunca vai à tela: rótulo de enum
 * vem do dicionário de interface.
 */
export const ROTULO_DA_ACAO: Record<string, string> = {
  user_created: "Usuário criado",
  // Sem "pelo admin" no rótulo: a reemissão também vem do comando de operação, e quem fez é o
  // que a coluna Ator diz.
  user_password_reset: "Senha redefinida",
  user_role_changed: "Papel alterado",
  user_deactivated: "Usuário desativado",
  user_reactivated: "Usuário reativado",
  password_changed: "Senha trocada",
  first_access_password_changed: "Senha do primeiro acesso trocada",
  login_succeeded: "Acesso",
  login_failed: "Falha de acesso",
  // O irmão sem parêntese é o papel sem a ação — o 403 que sobra do `exigirPapel`. Dizer só
  // "Acesso negado" o deixava ambíguo ao lado dos três que trazem a causa entre parênteses.
  forbidden: "Acesso negado (sem permissão)",
  forbidden_csrf: "Acesso negado (sessão)",
  forbidden_origin: "Acesso negado (origem)",
  forbidden_password_change_pending: "Acesso negado (senha temporária)",
  webhook_signature_invalid: "Webhook com assinatura inválida",
  channel_disconnected: "Número desconectado",
  channel_connected: "Número conectado",
  channel_account_update: "Número atualizado pelo provedor",
  message_edited: "Mensagem editada pelo contato",
  message_revoked: "Mensagem apagada pelo contato",
  message_reacted: "Reação do contato",
  conversation_claimed: "Conversa assumida",
  conversation_released: "Conversa liberada",
  conversation_closed: "Conversa encerrada",
  // Sem ator: quem devolve à fila é a varredura, e o detalhe diz de quem era a posse.
  conversation_claim_expired: "Posse da conversa expirada",
  // O ato de mudar a política da escola (#228): o horário de atendimento e o SLA. O alvo é vazio —
  // a política é uma só, e o ato já diz sobre o que ele foi; o detalhe traz o antes → depois.
  attendance_policy_changed: "Política de atendimento alterada",
  // O ato de editar o playbook (#96, ADR-024): salvar vale na hora, e cada edição entra na trilha.
  // O alvo também é vazio — o playbook é um só —, e o detalhe traz o antes → depois compacto.
  playbook_changed: "Playbook alterado",
};

/** As ações do filtro, em ordem alfabética do rótulo. */
export const ACOES_ORDENADAS = Object.entries(ROTULO_DA_ACAO).sort((a, b) => a[1].localeCompare(b[1], "pt-BR"));

/** Ação desconhecida cai no próprio código: a trilha é da ADR-018 e cresce com as fases. */
export function rotuloDaAcao(codigo: string): string {
  return ROTULO_DA_ACAO[codigo] ?? codigo;
}

/**
 * A natureza do alvo, pela ação. O alvo que é **usuário** vem resolvido no e-mail
 * (`alvo_email`); os demais são referência técnica — um caminho pedido, o número da escola ou
 * a mensagem —, e o prefixo diz qual, para o id não aparecer solto.
 */
const TIPO_DO_ALVO: Record<string, "caminho" | "numero" | "mensagem" | "conta" | "conversa"> = {
  forbidden: "caminho",
  forbidden_csrf: "caminho",
  forbidden_origin: "caminho",
  forbidden_password_change_pending: "caminho",
  channel_disconnected: "numero",
  channel_connected: "numero",
  channel_account_update: "numero",
  message_edited: "mensagem",
  message_revoked: "mensagem",
  message_reacted: "mensagem",
  login_failed: "conta",
  conversation_claimed: "conversa",
  conversation_released: "conversa",
  conversation_closed: "conversa",
  conversation_claim_expired: "conversa",
};

const PREFIXO_DO_ALVO: Record<string, string> = {
  numero: "número",
  mensagem: "mensagem",
  conta: "conta",
  conversa: "conversa",
};

/**
 * O recurso pedido, pelo segmento que a API usa: `/api/v1/users` é "Usuários". É o vocabulário da
 * tela — o mesmo do menu —, para a trilha não falar em rota: quem lê a linha pergunta **o que** foi
 * negado, e não por que caminho. O caminho continua sendo o que fica gravado (ADR-018).
 */
const RECURSO_DO_CAMINHO: Record<string, string> = {
  users: "Usuários",
  conversas: "Conversa",
  pendencias: "Pendências",
  "politica-de-atendimento": "Política de atendimento",
  playbook: "Playbook",
  leads: "Qualificação",
  auditoria: "Auditoria",
  templates: "Templates",
  eventos: "Tempo real",
  login: "Sessão",
  logout: "Sessão",
};

/**
 * rotuloDoCaminho é o recurso pedido pelo nome, e o caminho cru quando ele não está no mapa: a linha
 * nunca fica pior do que estava, só menos bonita para o recurso que ainda não tem nome.
 */
export function rotuloDoCaminho(caminho: string): string {
  const recurso = RECURSO_DO_CAMINHO[caminho.split("/")[3] ?? ""];
  return recurso ?? `caminho ${caminho}`;
}

/** rotuloDoAlvo diz **sobre o que** o ato foi: o e-mail do usuário, ou a referência rotulada. */
export function rotuloDoAlvo(acao: string, alvoEmail: string | null | undefined, alvo: string): string {
  if (alvoEmail) {
    return alvoEmail;
  }
  if (!alvo) {
    return "—";
  }
  const tipo = TIPO_DO_ALVO[acao];
  if (tipo === "caminho") {
    return rotuloDoCaminho(alvo);
  }
  return tipo ? `${PREFIXO_DO_ALVO[tipo]} ${alvo}` : alvo;
}

/**
 * caminhoDoAlvo é para onde a linha da trilha leva. Nas ações de conversa o alvo **é** o id dela.
 * Nas ações de mensagem o alvo é o wamid — que não tem tela —, e a conversa vem **resolvida** na
 * leitura (`conversa_id`): o link sai dela, e o alvo continua sendo a referência da mensagem. Nos
 * demais (caminho pedido, número) não há para onde ir, e a linha fica texto. Sem a conversa — linha
 * antiga cuja mensagem não é mais nossa — a ação de mensagem também não linka.
 */
export function caminhoDoAlvo(acao: string, alvo: string, conversaId?: string | null): string | null {
  const tipo = TIPO_DO_ALVO[acao];
  if (tipo === "conversa") {
    return alvo ? `/conversas/${alvo}` : null;
  }
  if (tipo === "mensagem" && conversaId) {
    return `/conversas/${conversaId}`;
  }
  return null;
}

/**
 * Os detalhes que são código nosso e ganham palavra na tela. O registro guarda o código estável,
 * e a tradução é da interface — assim a linha antiga também fica legível.
 */
const ROTULO_DO_DETALHE: Record<string, string> = {
  reaction: "Reação adicionada",
  reaction_removed: "Reação removida",
  // O comando de operação cria o primeiro usuário e reemite senha **sem ator**: sem este rótulo, a
  // coluna mostraria a palavra "bootstrap", que ninguém lê como "não passou pela API".
  bootstrap: "pelo comando de operação",
  operacao: "pelo comando de operação",
};

/**
 * rotuloDoDetalhe é o "Detalhe" da trilha: o que a linha não diz sozinha. Quatro formas chegam
 * aqui — o usuário que o detalhe guarda pelo id (quem tinha a posse expirada), que vem resolvido
 * no e-mail; código nosso (a reação); a troca de papel (`papel → papel`); e o evento do provedor
 * (vocabulário dele, que fica como veio). O vazio é travessão: não há detalhe, e não é falha.
 */
export function rotuloDoDetalhe(detalhe: string, detalheEmail?: string | null): string {
  if (detalheEmail) {
    return detalheEmail;
  }
  if (!detalhe) {
    return "—";
  }
  if (ROTULO_DO_DETALHE[detalhe]) {
    return ROTULO_DO_DETALHE[detalhe];
  }
  const [de, para] = detalhe.split(" → ");
  if (para && PAPEIS.includes(de as Papel) && PAPEIS.includes(para as Papel)) {
    return `${ROTULO_DO_PAPEL[de as Papel]} → ${ROTULO_DO_PAPEL[para as Papel]}`;
  }
  return detalhe;
}

/** quando formata a data no fuso da escola; vazio vira travessão, que é "nunca aconteceu". */
export function quando(iso: string | null | undefined): string {
  if (!iso) {
    return "—";
  }
  return new Intl.DateTimeFormat("pt-BR", {
    timeZone: FUSO_DA_ESCOLA,
    dateStyle: "short",
    timeStyle: "short",
  }).format(new Date(iso));
}

/**
 * O fim do arquivo é do **histórico da conversa** (F0.4): o vocabulário da thread. Cada mapa é a
 * tradução de um enum do contrato — o valor cru (`nao_suportado`, `delivered`) nunca vai à tela.
 */

/** Rótulo do tipo da mensagem. `escolha` é o clique em botão ou lista; `nao_suportado`, o que o
 * canal não soube entregar; `outro`, o tipo que ainda não conhecemos. */
export const ROTULO_DO_TIPO: Record<Mensagem["tipo"], string> = {
  texto: "Texto",
  imagem: "Imagem",
  video: "Vídeo",
  audio: "Áudio",
  documento: "Documento",
  figurinha: "Figurinha",
  localizacao: "Localização",
  contato: "Contato",
  escolha: "Resposta de botão",
  template: "Template",
  nao_suportado: "Não suportado pelo canal",
  outro: "Outro tipo",
};

/** Rótulo do tipo de mídia: o marcador do anexo, porque o conteúdo não vem pela API (ADR-017). */
export const ROTULO_DA_MIDIA: Record<MidiaDaMensagem["tipo"], string> = {
  imagem: "Imagem",
  video: "Vídeo",
  documento: "Documento",
  audio: "Áudio",
  voz: "Mensagem de voz",
  figurinha: "Figurinha",
  outro: "Anexo",
};

/** Rótulo da entrega da mensagem **nossa**; a entrada não tem status. */
export const ROTULO_DA_ENTREGA: Record<StatusDaMensagem, string> = {
  pendente: "Pendente",
  enviada: "Enviada",
  entregue: "Entregue",
  lida: "Lida",
  falhou: "Falhou",
  cancelada: "Cancelada",
};

/**
 * autorDaMensagem nomeia quem escreveu a linha. Quem da equipe enviou vem resolvido no e-mail; a
 * entrada é do contato, e o nome dele é da conversa — não da mensagem; `app` é o atendente pelo
 * celular, e uma saída nossa sem autor é do bot (é o que a ausência de autor quer dizer no
 * contrato).
 */
export function autorDaMensagem(mensagem: Mensagem, contato: string): string {
  if (mensagem.autor) {
    return mensagem.autor.email;
  }
  if (mensagem.direcao === "entrada") {
    return contato;
  }
  return mensagem.origem === ("app" satisfies OrigemDaMensagem) ? "pelo app do WhatsApp" : "pelo bot";
}

/**
 * textoDaMensagem é o que a thread mostra no lugar do balão: o texto, o marcador do anexo, ou o
 * que sobrou depois de o contato apagar — o conteúdo apagado **não** volta (ADR-019).
 */
export function textoDaMensagem(mensagem: Mensagem): string {
  if (mensagem.apagada_em) {
    return "Mensagem apagada pelo contato.";
  }
  if (mensagem.midia) {
    const nome = mensagem.midia.nome ? `: ${mensagem.midia.nome}` : "";
    const legenda = mensagem.midia.legenda ? ` — ${mensagem.midia.legenda}` : "";
    return `${ROTULO_DA_MIDIA[mensagem.midia.tipo]}${nome}${legenda}`;
  }
  if (mensagem.corpo) {
    return mensagem.corpo;
  }
  if (mensagem.tipo === "nao_suportado") {
    return "O canal não entregou esta mensagem.";
  }
  return "Mensagem sem conteúdo.";
}

/** Rótulo da categoria do template (ADR-001). Nunca exibir o valor cru (`autenticacao`). */
export const ROTULO_DA_CATEGORIA: Record<CategoriaDeTemplate, string> = {
  marketing: "Marketing",
  utilidade: "Utilidade",
  autenticacao: "Autenticação",
  outra: "Outra",
};

/** Rótulo do motivo de o template não ser enviável: é o que a escolha mostra no lugar do botão. */
export const ROTULO_DO_MOTIVO: Record<string, string> = {
  sem_opt_in: "o contato ainda não aceitou receber ofertas",
};

/**
 * dinheiro formata centavos no padrão brasileiro — a formatação é da borda de exibição, e o valor
 * trafega inteiro (padrão de frontend). Nulo é "sem preço configurado", e vira travessão.
 */
export function dinheiro(centavos: number | null | undefined): string {
  if (centavos === null || centavos === undefined) {
    return "—";
  }
  return new Intl.NumberFormat("pt-BR", { style: "currency", currency: "BRL" }).format(centavos / 100);
}

/**
 * restanteDaJanela diz quanto falta para a janela de mensagem livre fechar, no formato curto da
 * tela. A janela é do negócio, e o texto é do atendente: "18 h", "12 min", "menos de 1 min".
 */
export function restanteDaJanela(expiraEm: string | null | undefined, agora: Date = new Date()): string {
  if (!expiraEm) {
    return "sem prazo conhecido";
  }
  const minutos = Math.floor((new Date(expiraEm).getTime() - agora.getTime()) / 60_000);
  if (minutos <= 0) {
    return "fechando agora";
  }
  if (minutos < 60) {
    return `${minutos} min`;
  }
  const horas = Math.floor(minutos / 60);
  if (horas < 24) {
    return minutos % 60 === 0 ? `${horas} h` : `${horas} h ${minutos % 60} min`;
  }
  return `${Math.floor(horas / 24)} d`;
}

/**
 * marcasDaMensagem é o rodapé da linha: a entrega da nossa, e o que o contato fez com ela. Edição,
 * exclusão e reação são **estado** da mensagem, e não mensagem nova (ADR-016).
 */
export function marcasDaMensagem(mensagem: Mensagem): string[] {
  const marcas: string[] = [];
  if (mensagem.status) {
    marcas.push(ROTULO_DA_ENTREGA[mensagem.status]);
  }
  if (mensagem.editada_em) {
    marcas.push("editada pelo contato");
  }
  if (mensagem.reacao) {
    marcas.push(`reagiu com ${mensagem.reacao.emoji}`);
  }
  return marcas;
}

/**
 * A seção da tela de **Pendências** (F0.7): o vocabulário do que o sistema espera de alguém. O item
 * chega pronto do servidor; a tela traduz o `tipo`, formata a espera e agrupa.
 */

/**
 * Rótulo de cada tipo de pendência. O `tipo` é catálogo **aberto** no contrato, como a `action` da
 * trilha: os demais tipos do F0.7 entram como valor novo, sem mudar a rota. O valor cru
 * (`sla_estourando`) nunca vai à tela.
 */
export const ROTULO_DO_TIPO_DE_PENDENCIA: Record<string, string> = {
  sla_estourando: "SLA estourando",
};

/** Tipo desconhecido cai no próprio código: o catálogo cresce por fases, e a tela acompanha. */
export function rotuloDoTipoDePendencia(codigo: string): string {
  return ROTULO_DO_TIPO_DE_PENDENCIA[codigo] ?? codigo;
}

/**
 * esperaUtil formata a espera **útil** que o servidor calculou — o relógio que só corre em horário
 * de atendimento (ADR-005) — no formato curto da tela: "35 min", "2 h", "1 d 3 h". A tela não refaz
 * a conta: o fuso, o almoço e o fim de semana não cabem no navegador, e a espera de parede diria
 * outra coisa.
 */
export function esperaUtil(segundos: number): string {
  const minutos = Math.floor(segundos / 60);
  if (minutos < 1) {
    return "menos de 1 min";
  }
  if (minutos < 60) {
    return `${minutos} min`;
  }
  const horas = Math.floor(minutos / 60);
  if (horas < 24) {
    return minutos % 60 === 0 ? `${horas} h` : `${horas} h ${minutos % 60} min`;
  }
  const dias = Math.floor(horas / 24);
  const horasRestantes = horas % 24;
  return horasRestantes === 0 ? `${dias} d` : `${dias} d ${horasRestantes} h`;
}

/** Um grupo da lista de pendências: o tipo e os itens dele, na ordem em que o servidor os devolveu. */
export type GrupoDePendencias = { tipo: string; itens: Pendencia[] };

/**
 * agruparPorTipo agrupa o que o sistema espera de alguém pelo `tipo`, preservando a **ordem do
 * servidor** — a gravidade, na v0.1 a maior espera útil primeiro. A ordem dos grupos é a da primeira
 * aparição do tipo, de modo que o tipo mais grave venha primeiro; dentro do grupo, a ordem também é
 * a do servidor. A tela não reordena por conta própria: duas ordens para a mesma lista é como elas
 * passam a divergir.
 */
export function agruparPorTipo(pendencias: Pendencia[]): GrupoDePendencias[] {
  const grupos: GrupoDePendencias[] = [];
  const porTipo = new Map<string, GrupoDePendencias>();
  for (const pendencia of pendencias) {
    let grupo = porTipo.get(pendencia.tipo);
    if (!grupo) {
      grupo = { tipo: pendencia.tipo, itens: [] };
      porTipo.set(pendencia.tipo, grupo);
      grupos.push(grupo);
    }
    grupo.itens.push(pendencia);
  }
  return grupos;
}

/**
 * A seção da tela da **política da escola** (#228): o horário de atendimento e o SLA. O dia da
 * semana e os minutos desde a meia-noite são o formato do contrato; a tela os traduz para o nome
 * do dia e para o `HH:MM` do input.
 */

/** Rótulo de cada dia da semana. O valor cru (`1`) nunca vai à tela. */
export const ROTULO_DO_DIA_DA_SEMANA: Record<number, string> = {
  0: "Domingo",
  1: "Segunda",
  2: "Terça",
  3: "Quarta",
  4: "Quinta",
  5: "Sexta",
  6: "Sábado",
};

/**
 * A ordem em que os dias aparecem: a **semana da escola**, de segunda a domingo. O contrato guarda
 * `0=domingo .. 6=sábado` (o `time.Weekday`), mas quem edita pensa a semana começando na segunda.
 */
export const DIAS_DA_SEMANA: number[] = [1, 2, 3, 4, 5, 6, 0];

/**
 * minutosParaHora traduz minutos desde a meia-noite para o `HH:MM` de um input `time`. O input não
 * aceita `24:00`, então 1440 — a meia-noite seguinte — vira `00:00`; quem o lê de volta como fim
 * sabe a diferença (horaDoFimParaMinutos).
 */
export function minutosParaHora(minutos: number): string {
  if (minutos >= 1440) {
    return "00:00";
  }
  const hora = Math.floor(minutos / 60);
  const minuto = minutos % 60;
  return `${String(hora).padStart(2, "0")}:${String(minuto).padStart(2, "0")}`;
}

/** horaParaMinutos traduz o `HH:MM` de um input `time` para minutos desde a meia-noite. */
export function horaParaMinutos(hora: string): number {
  const [h = 0, m = 0] = hora.split(":").map(Number);
  return h * 60 + m;
}

/**
 * horaDoFimParaMinutos lê o **fim** de uma faixa. O fim é exclusivo, e `00:00` é a meia-noite
 * seguinte (1440), e não o zero — que seria uma faixa que termina antes de começar. Não há
 * ambiguidade: uma faixa cujo fim é zero nunca é válida (o início tem de ser menor).
 */
export function horaDoFimParaMinutos(hora: string): number {
  return hora === "00:00" ? 1440 : horaParaMinutos(hora);
}

/** Uma linha de faixa no formulário: o início e o fim como o input `time` os mostra. */
export type LinhaDeFaixa = { inicio: string; fim: string };

/**
 * posicoesDasFaixas dá, para cada faixa na ordem em que o PUT a envia (a ordem de `DIAS_DA_SEMANA`
 * e, dentro do dia, a das linhas), o dia e a posição na tela. É o que liga o `faixas[i]` do erro do
 * servidor à linha que o admin vê — o servidor conta a lista achatada, e a tela a mostra agrupada.
 */
export function posicoesDasFaixas(dias: Record<number, LinhaDeFaixa[]>): { dia: number; posicao: number }[] {
  const posicoes: { dia: number; posicao: number }[] = [];
  for (const dia of DIAS_DA_SEMANA) {
    (dias[dia] ?? []).forEach((_, posicao) => posicoes.push({ dia, posicao }));
  }
  return posicoes;
}

/**
 * A seção da tela do **playbook** (#101, ADR-024): o vocabulário do roteiro. Como no resto do
 * dicionário, o valor cru (`lista_fixa`, `utility`) nunca vai à tela.
 *
 * O que a tela do playbook **não** mostra cru não é só enum: são os **nomes de encanamento** — a
 * chave da pergunta (`q_nome`), a do texto (`faq_estacionamento`) e o marcador do dado da escola
 * (`ENDEREÇO`). Os três continuam existindo e nenhum pode sumir: o contrato os exige (o `PUT` é do
 * conjunto), a chave do texto **é** o nome do template no provedor (ADR-025) e o marcador é o que
 * liga o texto do roteiro ao dado da escola (ADR-024, regra 8). O que muda é o **lugar** deles: eles
 * descem a "detalhe técnico", e quem a escola lê primeiro é o que ela reconhece — o **quando** a
 * mensagem sai, **o que** a pergunta fala, **que dado** falta escrever.
 */

/** Rótulo do tipo de resposta da pergunta (ADR-024, regra 5). A ajuda abaixo explica cada um. */
export const ROTULO_DO_TIPO_DE_RESPOSTA: Record<TipoDeResposta, string> = {
  aberta: "Texto livre",
  fechada: "Opções para escolher",
};

export const TIPOS_DE_RESPOSTA: TipoDeResposta[] = ["aberta", "fechada"];

/**
 * Rótulo da fonte das alternativas (ADR-024, regra 5). A lista fixa é **dado**, que a escola edita;
 * as demais são **derivadas** do próprio sistema, e o rótulo diz isso sem a palavra "sistema" — quem
 * manda na vaga é a turma, e é a turma que a escola conhece.
 */
export const ROTULO_DA_FONTE_DE_ALTERNATIVAS: Record<FonteDeAlternativas, string> = {
  lista_fixa: "A lista que eu escrevo aqui",
  turmas: "As turmas com vaga",
  modalidades: "As modalidades que a escola atende",
  objecoes: "Os motivos de objeção já registrados",
};

export const FONTES_DE_ALTERNATIVAS: FonteDeAlternativas[] = ["lista_fixa", "turmas", "modalidades", "objecoes"];

/**
 * O que cada fonte significa, na frase que a tela mostra **abaixo** da escolha. Só a lista fixa se
 * edita; nas outras, quem escreve a lista é o sistema, e a frase diz de onde ela sai — para ninguém
 * procurar onde mexer.
 */
export const ONDE_NASCEM_AS_ALTERNATIVAS: Record<FonteDeAlternativas, string> = {
  lista_fixa: "As opções são suas: escreva abaixo as respostas que vão aparecer para a pessoa.",
  turmas: "As opções vêm das turmas com vaga, e não se editam aqui: quem manda na vaga é a turma.",
  modalidades:
    "As opções vêm das modalidades que a escola atende, e não se editam aqui: quem manda é o cadastro de turmas.",
  objecoes:
    "As opções vêm dos motivos de objeção já registrados, e não se editam aqui: quem os registra é o atendimento.",
};

/**
 * Rótulo da **categoria de envio** do playbook (ADR-024, regra 7), que decide custo e risco no
 * provedor. O rótulo é o que a escola reconhece no dia a dia — "só dentro da conversa", "oferta" —, e
 * não o nome que a Meta dá à categoria. Não confundir com `ROTULO_DA_CATEGORIA`, que é a categoria do
 * **template** do catálogo (`utilidade`, `marketing`, `autenticacao`): são enums diferentes, com
 * nomes parecidos.
 */
export const ROTULO_DA_CATEGORIA_DE_ENVIO: Record<CategoriaDeEnvio, string> = {
  service: "Só dentro da conversa",
  utility: "Aviso que pode chegar depois",
  marketing: "Oferta",
};

export const CATEGORIAS_DE_ENVIO: CategoriaDeEnvio[] = ["service", "utility", "marketing"];

/** A ajuda de cada categoria: a consequência dela, na língua da escola. */
export const O_QUE_A_CATEGORIA_SIGNIFICA: Record<CategoriaDeEnvio, string> = {
  service:
    "Sai só se a pessoa escreveu para a escola nas últimas 24 horas. Não tem custo nem precisa de aprovação.",
  utility:
    "Pode chegar mesmo sem conversa aberta — o lembrete da aula é assim. O WhatsApp precisa aprovar um modelo com este texto, e a aprovação tem custo.",
  marketing:
    "Oferta ou promoção. Também precisa de modelo aprovado, e só chega a quem aceitou receber ofertas.",
};

/**
 * O que acontece com o envio, dada a categoria que a tela **está editando** e o que o canal respondeu
 * (`template_aprovado`). É o **selo** da mensagem: a escola não precisa saber o que é `utility`, mas
 * precisa saber se a mensagem sai — e, quando não sai, por quê.
 */
export function oQueAconteceNoEnvio(categoria: CategoriaDeEnvio, aprovado: boolean): string {
  switch (categoria) {
    case "service":
      return "Sai dentro da conversa — nas 24 horas seguintes à última mensagem da pessoa.";
    case "utility":
    case "marketing":
      return aprovado
        ? "Sai sempre: o WhatsApp já aprovou o modelo."
        : "Fora da conversa ela ainda não sai: o WhatsApp não aprovou o modelo.";
  }
}

/** O título e o gatilho de cada texto do roteiro, e em que momento do atendimento ele aparece. */
export type RotuloDaMensagem = {
  /** O título curto: o que a mensagem é, na palavra da escola. */
  titulo: string;
  /** **Quando** ela sai — o gatilho do roteiro, em uma linha (`negocio/roteiros.md`). */
  quando: string;
  /** O momento do atendimento: é por ele que a tela agrupa as mensagens. */
  grupo: string;
};

/**
 * O vocabulário dos textos do roteiro, pela chave que o servidor guarda (`boas_vindas`,
 * `lembrete_d_menos_1`). É o mesmo movimento de `ROTULO_DA_ACAO`: chave estável que o produto
 * conhece, rótulo que a escola lê.
 *
 * Duas decisões declaradas:
 *
 * - o **título** vem daqui e o **gatilho** vem de `negocio/roteiros.md`, que é a fonte — este mapa é
 *   um **espelho** dela, e a dívida é a mesma que a tela já paga em `ROTULO_DA_ACAO`: mensagem nova no
 *   roteiro sem entrada aqui aparece pelo próprio nome. O teste `dicionario.test.ts` trava o espelho
 *   contra o seed, e é ele que impede a divergência silenciosa;
 * - o **gatilho não é campo do modelo**. Ele diz quando a mensagem sai, é o que a escola usa para
 *   reconhecê-la, e hoje vive só na documentação do produto — a lacuna está no relatório da #101.
 */
export const MENSAGENS_DO_ROTEIRO: Record<string, RotuloDaMensagem> = {
  boas_vindas: {
    titulo: "Boas-vindas",
    quando: "Primeira mensagem da pessoa, por palavra-chave ou por anúncio.",
    grupo: "Entrada",
  },
  boas_vindas_reels: {
    titulo: "Boas-vindas de quem veio do Reels",
    quando: "Primeira mensagem vinda de campanha de Reels.",
    grupo: "Entrada",
  },
  fora_do_horario: {
    titulo: "Aviso de fora do horário",
    quando: "Linha anexada à primeira resposta, fora do expediente.",
    grupo: "Entrada",
  },
  aviso_horario_aluno: {
    titulo: "Aviso de horário para quem já é aluno",
    quando: "Aluno ou ex-aluno escreve fora do expediente.",
    grupo: "Entrada",
  },
  retomada_experimental: {
    titulo: "Retomada de quem já fez aula",
    quando: "Contato já fez aula experimental antes. Não ganha segunda aula gratuita.",
    grupo: "Entrada",
  },
  confirmacao: {
    titulo: "Confirmação para o responsável",
    quando: "A pessoa escolhe o horário e a vaga é reservada. Aula de criança, dita a quem responde por ela.",
    grupo: "Agendamento",
  },
  localizacao_agendamento: {
    titulo: "Endereço, logo depois da confirmação",
    quando: "No mesmo minuto da confirmação, para a pessoa tocar no mapa.",
    grupo: "Agendamento",
  },
  lembrete_d_menos_1: {
    titulo: "Lembrete da véspera",
    quando: "Véspera da aula, às 18h.",
    grupo: "Agendamento",
  },
  lembrete_d_menos_1_aluno: {
    titulo: "Lembrete da véspera — quando o aluno fala por si",
    quando: "Véspera da aula, às 18h, quando quem escreve é o aluno.",
    grupo: "Agendamento",
  },
  lembrete_d_0: {
    titulo: "Lembrete do dia da aula",
    quando: "2 horas antes do início da aula, com piso às 8h da manhã.",
    grupo: "Agendamento",
  },
  reagendamento_apos_falta: {
    titulo: "Convite para remarcar depois da falta",
    quando: "48 horas depois de a equipe marcar a falta. Sai uma vez só.",
    grupo: "Agendamento",
  },
  reagendamento_apos_falta_aluno: {
    titulo: "Convite para remarcar depois da falta — quando o aluno fala por si",
    quando: "48 horas depois de a equipe marcar a falta, e quem escreve é o aluno. Sai uma vez só.",
    grupo: "Agendamento",
  },
  confirmacao_template: {
    titulo: "Confirmação fora da conversa",
    quando: "A aula é agendada sem a pessoa ter escrito para a escola agora.",
    grupo: "Agendamento",
  },
  reagendamento_template: {
    titulo: "Convite para remarcar fora da conversa",
    quando: "A falta é reofertada sem conversa aberta.",
    grupo: "Agendamento",
  },
  confirmacao_teen: {
    titulo: "Confirmação para adolescentes e adultos",
    quando: "A mesma escolha, quando quem vai dançar tem 12 anos ou mais.",
    grupo: "Agendamento",
  },
  pos_aula: {
    titulo: "Agradecimento depois da aula",
    quando: "2 horas depois da aula, se a conversa ainda estiver aberta.",
    grupo: "Depois da aula",
  },
  pos_aula_aluno: {
    titulo: "Agradecimento depois da aula — quando o aluno fala por si",
    quando: "2 horas depois da aula, com a conversa aberta e quem escreve sendo o aluno.",
    grupo: "Depois da aula",
  },
  fechamento_gentil: {
    titulo: "Encerramento gentil",
    quando: "A pessoa sinaliza que a conversa acabou — “ok”, “obrigada”.",
    grupo: "Depois da aula",
  },
  reencaminhar: {
    titulo: "Assunto que a professora responde",
    quando: "Primeira mensagem fora do roteiro, que as dúvidas abaixo não cobrem.",
    grupo: "Fora do roteiro",
  },
  escalonamento: {
    titulo: "Passagem para a equipe",
    quando: "Segunda mensagem fora do roteiro, pedido de humano ou assunto sensível.",
    grupo: "Fora do roteiro",
  },
  retomada: {
    titulo: "Retomada da conversa parada",
    quando: "22 horas sem resposta, no meio da qualificação.",
    grupo: "Fora do roteiro",
  },
  faixa_inexistente: {
    titulo: "Sem turma para essa idade",
    quando: "Não existe turma para a idade ou a modalidade.",
    grupo: "Fora do roteiro",
  },
  faixa_inexistente_aluno: {
    titulo: "Sem turma para essa idade — quando o aluno fala por si",
    quando: "Não existe turma para a idade ou a modalidade, e quem escreve é o aluno.",
    grupo: "Fora do roteiro",
  },
  sem_vaga: {
    titulo: "Turmas completas",
    quando: "Nenhuma turma compatível tem vaga.",
    grupo: "Fora do roteiro",
  },
  sem_vaga_aluno: {
    titulo: "Turmas completas — quando o aluno fala por si",
    quando: "Nenhuma turma compatível tem vaga, e quem escreve é o aluno.",
    grupo: "Fora do roteiro",
  },
  abaixo_da_idade_minima: {
    titulo: "Criança abaixo da idade mínima",
    quando: "A idade informada é menor que a idade mínima do cadastro.",
    grupo: "Fora do roteiro",
  },
  faq_duracao: {
    titulo: "Dúvida: quanto dura a aula",
    quando: "A pessoa pergunta a duração.",
    grupo: "Dúvidas frequentes",
  },
  faq_vestimenta: {
    titulo: "Dúvida: o que vestir",
    quando: "A pessoa pergunta o que levar para a primeira aula.",
    grupo: "Dúvidas frequentes",
  },
  faq_estacionamento: {
    titulo: "Dúvida: estacionamento e acesso",
    quando: "A pessoa pergunta onde estacionar ou como entrar.",
    grupo: "Dúvidas frequentes",
  },
  faq_pagamento: {
    titulo: "Dúvida: formas de pagamento",
    quando: "A pessoa pergunta como se paga.",
    grupo: "Dúvidas frequentes",
  },
  preco: {
    titulo: "Dúvida: preço",
    quando: "A pessoa pergunta o valor durante a qualificação.",
    grupo: "Dúvidas frequentes",
  },
  localizacao: {
    titulo: "Dúvida: onde fica a escola",
    quando: "A pessoa pergunta o endereço.",
    grupo: "Dúvidas frequentes",
  },
  pergunta_objecao: {
    titulo: "Pergunta o que pesou",
    quando: "A pessoa indica que não vai fechar — inclusive “vou pensar”.",
    grupo: "Retomada e objeções",
  },
  followup_24h: {
    titulo: "Retorno no dia seguinte",
    quando: "20 horas depois da última mensagem da pessoa, com a conversa aberta.",
    grupo: "Retomada e objeções",
  },
  followup_24h_aluno: {
    titulo: "Retorno no dia seguinte — quando o aluno fala por si",
    quando: "20 horas depois da última mensagem da pessoa, com a conversa aberta e quem escreve sendo o aluno.",
    grupo: "Retomada e objeções",
  },
  objecao_preco: {
    titulo: "Objeção: preço — responsável",
    quando: "A pessoa diz que o valor pesou.",
    grupo: "Retomada e objeções",
  },
  objecao_horario: {
    titulo: "Objeção: horário",
    quando: "A pessoa diz que o horário não serve.",
    grupo: "Retomada e objeções",
  },
  objecao_timidez: {
    titulo: "Objeção: timidez — responsável",
    quando: "A criança está com receio da ideia.",
    grupo: "Retomada e objeções",
  },
  objecao_transporte: {
    titulo: "Objeção: distância",
    quando: "A distância até a escola pesou.",
    grupo: "Retomada e objeções",
  },
  followup_valor: {
    titulo: "O que a escola tem de diferente",
    quando: "4 dias depois de a conversa ser encerrada sem matrícula.",
    grupo: "Retomada e objeções",
  },
  followup_valor_aluno: {
    titulo: "O que a escola tem de diferente — quando o aluno fala por si",
    quando: "4 dias depois de a conversa ser encerrada sem matrícula, e quem escreve é o aluno.",
    grupo: "Retomada e objeções",
  },
  followup_7d: {
    titulo: "Último convite",
    quando: "7 dias depois de a conversa ser encerrada sem matrícula.",
    grupo: "Retomada e objeções",
  },
  objecao_timidez_teen: {
    titulo: "Objeção: timidez — adolescentes e adultos",
    quando: "Quem vai fazer a aula está com receio, e tem 12 anos ou mais.",
    grupo: "Retomada e objeções",
  },
  objecao_preco_teen: {
    titulo: "Objeção: preço — adolescentes e adultos",
    quando: "Quem tem 12 anos ou mais falou do valor. Menor de 18: quem decide é o responsável.",
    grupo: "Retomada e objeções",
  },
  aniversario: {
    titulo: "Parabéns de aniversário",
    quando: "No aniversário de quem ainda não tem a idade mínima.",
    grupo: "Datas especiais",
  },
  opt_out_total: {
    titulo: "Confirmação de descadastro",
    quando: "A pessoa escreve SAIR, PARAR ou CANCELAR.",
    grupo: "Descadastro",
  },
  opt_out_marketing: {
    titulo: "Sem ofertas, mantendo os lembretes",
    quando: "A pessoa escreve SEM OFERTAS ou NÃO QUERO OFERTAS.",
    grupo: "Descadastro",
  },
  nao_aprovada: {
    titulo: "Avaliação de adaptação: não apta",
    quando: "A equipe registra que a criança ainda não está pronta para a turma.",
    grupo: "A equipe envia",
  },
  retorno_6_meses: {
    titulo: "Retorno depois dos meses combinados",
    quando: "Chega a data combinada de tentar de novo. Sai sempre fora da conversa.",
    grupo: "A equipe envia",
  },
  retorno_6_meses_aluno: {
    titulo: "Retorno depois dos meses combinados — quando o aluno fala por si",
    quando: "Chega a data combinada de tentar de novo, e quem escreve é o aluno. Sai sempre fora da conversa.",
    grupo: "A equipe envia",
  },
};

/** A ordem dos grupos na tela é a do atendimento: da entrada à equipe. */
export const GRUPOS_DE_MENSAGENS: string[] = [
  "Entrada",
  "Agendamento",
  "Depois da aula",
  "Fora do roteiro",
  "Dúvidas frequentes",
  "Retomada e objeções",
  "Datas especiais",
  "Descadastro",
  "A equipe envia",
];

/** O grupo de quem o produto ainda não conhece: mensagem criada pela escola, ou nova no roteiro. */
export const GRUPO_DAS_DESCONHECIDAS = "Outras mensagens";

/** rotuloDaMensagem é o título do texto do roteiro; sem entrada, cai na própria chave, como a ação. */
export function rotuloDaMensagem(nome: string): string {
  return MENSAGENS_DO_ROTEIRO[nome]?.titulo ?? nome;
}

/** quandoSai é o gatilho do texto, em uma linha; sem entrada, a tela não inventa um. */
export function quandoSai(nome: string): string {
  return MENSAGENS_DO_ROTEIRO[nome]?.quando ?? "";
}

/** grupoDaMensagem é o momento do atendimento em que o texto aparece na tela. */
export function grupoDaMensagem(nome: string): string {
  return MENSAGENS_DO_ROTEIRO[nome]?.grupo ?? GRUPO_DAS_DESCONHECIDAS;
}

/** Um dado da escola como a **escola** o reconhece: o que ela escreve ali, e para que serve. */
export type EntradaDoTextoDaEscola = {
  /** A pergunta que a escola entende — e o rótulo do campo. Onde o roteiro diz `[MARCADOR]`. */
  pergunta: string;
  /** A linha de ajuda: o que entra, e o que a mensagem faz com isso. */
  ajuda: string;
  /** O exemplo do campo vazio: ensina sem inventar o dado da escola. */
  exemplo: string;
  /** Como o texto é citado no aviso de pendência — "falta **o endereço**". */
  assunto: string;
  /** O bloco em que ele aparece: identidade, acesso, aula, diferencial, valores. */
  grupo: string;
};

/**
 * O vocabulário dos **textos da escola**, pelo marcador do contrato. O marcador é do produto e não se
 * edita (ADR-024, regra 8); o que a escola lê é uma **pergunta**, e a pergunta vem daqui.
 *
 * A ordem dos grupos é a da leitura de quem preenche, como a do seed: a identidade, o endereço e o
 * acesso, a operação da aula, o que a escola tem de diferente, e o comercial.
 */
export const TEXTOS_DA_ESCOLA: Record<MarcadorDaEscola, EntradaDoTextoDaEscola> = {
  ESCOLA: {
    pergunta: "Qual o nome da escola, como ele aparece nas mensagens?",
    ajuda: "É o nome que a família lê no meio das mensagens. Escreva como ele deve soar na frase.",
    exemplo: "Escola Piloto de Dança",
    assunto: "o nome da escola",
    grupo: "Identidade",
  },
  ENDEREÇO: {
    pergunta: "Qual o endereço da escola?",
    ajuda: "Rua, número, bairro e cidade — como você diria no WhatsApp.",
    exemplo: "Rua das Acácias, 120 — Jardim Europa, São Paulo",
    assunto: "o endereço",
    grupo: "Endereço e acesso",
  },
  "COMO CHEGAR / PORTARIA": {
    pergunta: "Como a família chega e entra na escola?",
    ajuda: "O que ajuda a achar a porta: a referência da rua, o interfone, o que a portaria pede.",
    exemplo: "Ficamos ao lado da padaria; no interfone, digite 12.",
    assunto: "como chegar e entrar",
    grupo: "Endereço e acesso",
  },
  "INFORMAÇÃO DE ESTACIONAMENTO": {
    pergunta: "Onde dá para estacionar?",
    ajuda: "O que existe perto: estacionamento próprio, conveniado, vaga na rua.",
    exemplo: "Temos convênio com o estacionamento da esquina.",
    assunto: "o estacionamento",
    grupo: "Endereço e acesso",
  },
  DURAÇÃO: {
    pergunta: "Quanto dura cada aula?",
    ajuda: "Vale para a aula experimental também: ela dura o mesmo que uma aula normal.",
    exemplo: "50 minutos",
    assunto: "a duração da aula",
    grupo: "A aula",
  },
  "ORIENTAÇÃO DE VESTIMENTA PARA A PRIMEIRA AULA": {
    pergunta: "O que a criança veste na primeira aula?",
    ajuda: "A primeira aula não exige uniforme: diga o que serve e o que ela deve trazer.",
    exemplo: "Venha com roupa confortável e meia; a sapatilha fica para depois.",
    assunto: "a roupa da primeira aula",
    grupo: "A aula",
  },
  DIFERENCIAL: {
    pergunta: "O que a sua escola tem de diferente?",
    ajuda:
      "Turma pequena, professora com formação, apresentação no fim do ano. Nunca invente prova social nem escassez.",
    exemplo: "Turmas de no máximo 12 alunas, com apresentação no fim do ano.",
    assunto: "o diferencial da escola",
    grupo: "O que nos diferencia",
  },
  "FORMAS DE PAGAMENTO": {
    pergunta: "Quais formas de pagamento vocês aceitam?",
    ajuda: "Só as formas. Valor e condição são apresentados na aula experimental, com o plano da turma.",
    exemplo: "Pix, cartão de crédito e boleto",
    assunto: "as formas de pagamento",
    grupo: "Valores",
  },
  "FAIXA DE PREÇO": {
    pergunta: "Entre quanto e quanto fica a mensalidade?",
    ajuda:
      "Só a faixa — o valor fechado nunca é dito pelo bot, e é apresentado na aula. Ex.: “de 300 a 450 reais por mês”.",
    exemplo: "de 300 a 450 reais por mês",
    assunto: "a faixa de preço",
    grupo: "Valores",
  },
};

/** A ordem dos blocos dos textos da escola na tela: a da leitura de quem preenche. */
export const GRUPOS_DE_TEXTO_DA_ESCOLA: string[] = [
  "Identidade",
  "Endereço e acesso",
  "A aula",
  "O que nos diferencia",
  "Valores",
];

/**
 * assuntoDoMarcador é como o dado entra na frase de pendência: "falta **o endereço**". Recebe texto
 * porque o marcador vem do **texto do roteiro**, e um marcador que o produto não conhece (o servidor o
 * recusaria) ainda tem de caber numa frase.
 */
export function assuntoDoMarcador(marcador: string): string {
  return textoDaEscolaDoMarcador(marcador)?.assunto ?? `o texto de [${marcador}]`;
}

/** A entrada do dicionário para um marcador; `undefined` para um que o produto não tem. */
export function textoDaEscolaDoMarcador(marcador: string): EntradaDoTextoDaEscola | undefined {
  return (TEXTOS_DA_ESCOLA as Record<string, EntradaDoTextoDaEscola | undefined>)[marcador];
}

/** A pergunta da escola para o marcador; sem entrada, cai no próprio marcador. */
export function perguntaDoMarcador(marcador: string): string {
  return textoDaEscolaDoMarcador(marcador)?.pergunta ?? marcador;
}
