import type {
  CategoriaDeTemplate,
  EstadoDaConversa,
  Mensagem,
  MidiaDaMensagem,
  OrigemDaMensagem,
  Papel,
  Pendencia,
  StatusDaMensagem,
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

