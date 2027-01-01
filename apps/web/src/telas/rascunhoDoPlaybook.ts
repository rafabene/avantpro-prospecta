import type {
  CategoriaDeEnvio,
  FonteDeAlternativas,
  MarcadorDaEscola,
  Playbook,
  TipoDeResposta,
} from "../api/client";
import { assuntoDoMarcador } from "./dicionario";

/**
 * A tela do **playbook** (#101, ADR-024): o roteiro inteiro num formulário só, salvo de uma vez pelo
 * `PUT` do conjunto. Aqui vive o que a tela **transforma** — a leitura do servidor no que o formulário
 * edita, e o rascunho de volta no corpo do `PUT` —, e nada disto depende do React: é o que os testes
 * cobrem sem navegador.
 *
 * A forma do rascunho **não** é a do contrato de propósito, e a diferença é sempre a mesma: o que é
 * **encanamento** sai da mão da escola e passa a ser **derivado**.
 *
 * - o input `number` entrega texto, e vazio é "a escola não definiu" para as coordenadas;
 * - a **ordem** da pergunta e da alternativa **é a posição na tela** (a escola reordena; ela não
 *   digita número);
 * - a **chave** (`nome`) e o **id da escolha** (`escolha_id`) existem e são obrigatórios no contrato,
 *   mas a escola não os digita: os que já existem são preservados — eles sobrevivem à edição, e a
 *   chave do texto **é** o nome do template no provedor (ADR-025) —, e os novos saem de um *slug* do
 *   que ela escreveu.
 */

/** Uma alternativa na tela: o `escolha_id` é a chave do fluxo, e a ordem sai da posição na lista. */
export type RascunhoDeAlternativa = { escolhaId: string; rotulo: string };

/**
 * Uma pergunta na tela. A pergunta **declara o que espera** (ADR-024, regra 5): a aberta não tem
 * fonte nem alternativa; a fechada diz de onde vêm as alternativas, e só a lista fixa as traz.
 *
 * O `nome` é a **chave** do roteiro (`q_nome`), e a `ordem` não está aqui: ela é a posição da lista.
 * Vazio no `nome` quer dizer "pergunta nova" — quem a batiza é o `playbookDoRascunho`.
 */
export type RascunhoDePergunta = {
  nome: string;
  texto: string;
  tipoResposta: TipoDeResposta;
  /** Vazio é "não escolheu ainda": o `PUT` manda o nulo e é o **servidor** que recusa, no campo. */
  fonte: "" | FonteDeAlternativas;
  alternativas: RascunhoDeAlternativa[];
};

/**
 * Um texto do playbook na tela. `templateAprovado` é **derivado da leitura** — quem o decide é o canal
 * do provedor —, e a tela só o mostra: ele não volta no `PUT` (que o ignora).
 */
export type RascunhoDeMensagem = {
  nome: string;
  texto: string;
  categoria: CategoriaDeEnvio;
  templateAprovado: boolean;
};

/** Um texto da escola na tela: o marcador é do produto (a escola não o edita), o valor é dela. */
export type RascunhoDeTextoDaEscola = { marcador: MarcadorDaEscola; valor: string };

/** O que a tela edita: a configuração como texto do input, e as listas como linhas. */
export type RascunhoDePlaybook = {
  avaliacaoIdadeMin: string;
  avaliacaoIdadeMax: string;
  retornoMeses: string;
  /** Vazio é "sem pin": as duas coordenadas andam juntas, e o vazio não vira (0,0). */
  latitude: string;
  longitude: string;
  linkMapa: string;
  perguntas: RascunhoDePergunta[];
  mensagens: RascunhoDeMensagem[];
  palavrasChave: string[];
  numerosTeste: string[];
  textosDaEscola: RascunhoDeTextoDaEscola[];
};

/**
 * Os marcadores que a escola escreve, na ordem em que ela preenche — identidade, endereço e acesso,
 * operação da aula, o que a escola tem de diferente, e o comercial. É o espelho do `enum` de
 * `TextoDaEscola` no contrato, que por sua vez espelha o `CHECK` da `texto_da_escola`: o vocabulário é
 * **do produto**, e a escola edita o valor, nunca o marcador.
 *
 * A tela o usa quando a escola ainda não tem playbook (o `404`): sem a lista, o formulário novo não
 * teria por onde começar a escrever. O teste cobra que esta lista e o contrato não divirjam; a
 * **pergunta** de cada marcador, e o bloco em que ele aparece, vivem em `TEXTOS_DA_ESCOLA`.
 */
export const MARCADORES_DA_ESCOLA: MarcadorDaEscola[] = [
  "ESCOLA",
  "ENDEREÇO",
  "COMO CHEGAR / PORTARIA",
  "INFORMAÇÃO DE ESTACIONAMENTO",
  "DURAÇÃO",
  "ORIENTAÇÃO DE VESTIMENTA PARA A PRIMEIRA AULA",
  "DIFERENCIAL",
  "FORMAS DE PAGAMENTO",
  "FAIXA DE PREÇO",
];

/** Uma pergunta nova e vazia. A posição dela é a da lista, e a chave nasce no salvar. */
export function perguntaVazia(): RascunhoDePergunta {
  return { nome: "", texto: "", tipoResposta: "aberta", fonte: "", alternativas: [] };
}

/** Uma alternativa nova e vazia: o rótulo é da escola, e o `escolha_id` nasce dele no salvar. */
export function alternativaVazia(): RascunhoDeAlternativa {
  return { escolhaId: "", rotulo: "" };
}

/**
 * semAcento é a forma de trabalho do texto: minúscula e sem marca de acento. É a mesma normalização
 * do servidor para casar a palavra-chave (`NormalizarPalavraChave`), e é a que a busca da tela usa.
 */
export function semAcento(texto: string): string {
  return texto.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();
}

/**
 * chaveDeTexto deriva a **chave** do que a escola escreveu — um *slug* em `[a-z0-9_]`, que é o que o
 * contrato guarda e o que o provedor aceita como nome de template (ADR-025). O resultado pode ser
 * vazio (o texto ainda está em branco), e é o chamador que decide o que fazer com isso.
 */
export function chaveDeTexto(texto: string, prefixo = ""): string {
  // O corpo é aparado **antes** do prefixo: um `replace` no fim comeria o `_` do próprio prefixo, e a
  // pergunta ainda sem texto viraria a chave `q` — que é de ninguém, e colidiria com a próxima.
  const corpo = semAcento(texto)
    .replace(/[^a-z0-9]+/g, "_")
    .replace(/^_+|_+$/g, "")
    .slice(0, 48)
    .replace(/_+$/, "");
  return corpo === "" ? "" : `${prefixo}${corpo}`;
}

/**
 * chaveLivre devolve a base quando ninguém a usou — a unicidade é do contrato, e o servidor recusa a
 * repetição —, e a mesma base com um sufixo quando ela já é de outra. É o que deixa duas perguntas
 * novas com o mesmo texto conviverem.
 */
export function chaveLivre(base: string, usadas: Set<string>): string {
  if (!usadas.has(base)) {
    return base;
  }
  for (let n = 2; ; n += 1) {
    const candidata = `${base}_${n}`;
    if (!usadas.has(candidata)) {
      return candidata;
    }
  }
}

/** rascunhoDoPlaybook traduz o playbook lido para a forma que o formulário edita. */
export function rascunhoDoPlaybook(pb: Playbook): RascunhoDePlaybook {
  return {
    avaliacaoIdadeMin: String(pb.avaliacao_idade_min),
    avaliacaoIdadeMax: String(pb.avaliacao_idade_max),
    retornoMeses: String(pb.retorno_meses),
    latitude: pb.latitude === null ? "" : String(pb.latitude),
    longitude: pb.longitude === null ? "" : String(pb.longitude),
    linkMapa: pb.link_mapa,
    perguntas: pb.perguntas.map((q) => ({
      nome: q.nome,
      texto: q.texto,
      tipoResposta: q.tipo_resposta,
      fonte: q.fonte_alternativas ?? "",
      alternativas: q.alternativas.map((o) => ({ escolhaId: o.escolha_id, rotulo: o.rotulo })),
    })),
    mensagens: pb.mensagens.map((m) => ({
      nome: m.nome,
      texto: m.texto,
      categoria: m.categoria,
      templateAprovado: m.template_aprovado === true,
    })),
    palavrasChave: [...pb.palavras_chave],
    numerosTeste: [...pb.numeros_teste],
    textosDaEscola: pb.textos_da_escola.map((t) => ({ marcador: t.marcador, valor: t.valor })),
  };
}

/**
 * rascunhoNovo é o ponto de partida de quem **nunca** configurou o playbook (o `404`): a configuração
 * inicial e os marcadores da escola, todos vazios. As perguntas e os textos começam vazios — quem os
 * escreve é a escola —, e o valor vazio dos marcadores é estado válido: é ele que mantém parada a
 * mensagem que o usa (ADR-024, regra 8), em vez de sair com lacuna.
 */
export function rascunhoNovo(): RascunhoDePlaybook {
  return {
    avaliacaoIdadeMin: "3",
    avaliacaoIdadeMax: "5",
    retornoMeses: "6",
    latitude: "",
    longitude: "",
    linkMapa: "",
    perguntas: [],
    mensagens: [],
    palavrasChave: [],
    numerosTeste: [],
    textosDaEscola: MARCADORES_DA_ESCOLA.map((marcador) => ({ marcador, valor: "" })),
  };
}

/** inteiro lê o campo numérico do formulário; vazio vira zero, e o servidor é quem o recusa. */
function inteiro(texto: string): number {
  return Math.trunc(Number(texto));
}

/**
 * numeroOuNulo lê uma coordenada: **vazio é "sem pin"**, e não zero — (0,0) é coordenada válida, e um
 * default que mente é pior que a ausência. As duas andam juntas, e quem confere isso é o servidor.
 */
function numeroOuNulo(texto: string): number | null {
  const limpo = texto.trim();
  return limpo === "" ? null : Number(limpo);
}

/**
 * playbookDoRascunho monta o corpo do `PUT` — o playbook inteiro. A ordem das listas é a da tela, e é
 * ela que casa o `perguntas[i]` do erro do servidor com a linha que o admin vê: o servidor conta a
 * lista como ela foi enviada.
 *
 * **A ordem sai da posição, e a chave sai do texto.** A pergunta e a alternativa vão com
 * `ordem = posição + 1`, e o `nome` e o `escolha_id` que já existem são preservados — eles
 * sobrevivem à edição, e é a chave que casa o texto com o template do canal (ADR-025) e o
 * `escolha_id` que continua o fluxo (regra 5). O que é novo ganha um *slug* do que a escola
 * escreveu, único no conjunto; é o preço de não pedir encanamento a quem não o conhece.
 *
 * O que a tela **não** envia: os campos derivados da leitura (`exige_template`, `template_aprovado`) e
 * os que pertencem à política de atendimento (o horário e o SLA) — o `PUT` os ignora, e mandá-los seria
 * fingir que a tela os decide.
 */
export function playbookDoRascunho(r: RascunhoDePlaybook): Playbook {
  const chavesDePergunta = new Set<string>();
  const nomesDeMensagem = new Set<string>();

  return {
    avaliacao_idade_min: inteiro(r.avaliacaoIdadeMin),
    avaliacao_idade_max: inteiro(r.avaliacaoIdadeMax),
    retorno_meses: inteiro(r.retornoMeses),
    latitude: numeroOuNulo(r.latitude),
    longitude: numeroOuNulo(r.longitude),
    link_mapa: r.linkMapa,
    perguntas: r.perguntas.map((q, i) => {
      const nome = chaveLivre(q.nome || chaveDeTexto(q.texto, "q_") || `q_${i + 1}`, chavesDePergunta);
      chavesDePergunta.add(nome);

      // A alternativa só existe para a pergunta fechada de **lista fixa**: o derivado não se copia, e a
      // aberta não tem alternativa (ADR-024, regra 5). A ordem da alternativa é a posição na tela.
      const deListaFixa = q.tipoResposta === "fechada" && q.fonte === "lista_fixa";
      const escolhas = new Set<string>();
      return {
        ordem: i + 1,
        nome,
        texto: q.texto,
        tipo_resposta: q.tipoResposta,
        // A aberta não tem fonte; a fechada manda a que declarou — se não declarou, o nulo vai ao
        // servidor, que recusa no campo (`FONTE_INCOERENTE`). A validação é do servidor, não do form.
        fonte_alternativas: q.tipoResposta === "fechada" && q.fonte !== "" ? q.fonte : null,
        alternativas: deListaFixa
          ? q.alternativas.map((a, k) => {
              const escolha_id = chaveLivre(
                a.escolhaId || chaveDeTexto(a.rotulo) || `opcao_${k + 1}`,
                escolhas,
              );
              escolhas.add(escolha_id);
              return { escolha_id, ordem: k + 1, rotulo: a.rotulo };
            })
          : [],
      };
    }),
    mensagens: r.mensagens.map((m, i) => {
      const nome = chaveLivre(m.nome || chaveDeTexto(m.texto) || `mensagem_${i + 1}`, nomesDeMensagem);
      nomesDeMensagem.add(nome);
      return { nome, texto: m.texto, categoria: m.categoria };
    }),
    palavras_chave: [...r.palavrasChave],
    numeros_teste: [...r.numerosTeste],
    textos_da_escola: r.textosDaEscola.map((t) => ({ marcador: t.marcador, valor: t.valor })),
  };
}

/**
 * situacaoDoTemplate é o que a linha do texto mostra. A categoria **que a tela está editando** decide
 * se o envio exige template aprovado (ADR-024, regra 7) — `utility` e `marketing` exigem, `service`
 * não —, e o `template_aprovado` da leitura diz se o canal já o aprovou. Trocar a categoria sem salvar
 * muda a primeira metade da frase e não a segunda: o status do provedor só se refaz na leitura
 * seguinte, e dizê-lo desde já seria inventar o que o canal ainda não respondeu.
 */
export function situacaoDoTemplate(
  categoria: CategoriaDeEnvio,
  templateAprovado: boolean,
): { exige: boolean; aprovado: boolean } {
  const exige = categoria === "utility" || categoria === "marketing";
  return { exige, aprovado: exige && templateAprovado };
}

/**
 * marcadorBase tira o índice da repetição do fim do marcador (`DIA E HORÁRIO 2` → `DIA E HORÁRIO`).
 * O número é da ocorrência, e não do nome — a mesma regra do servidor.
 */
function marcadorBase(nome: string): string {
  const limpo = nome.trim();
  const i = limpo.lastIndexOf(" ");
  if (i < 0) {
    return limpo;
  }
  return /^\d+$/.test(limpo.slice(i + 1)) ? limpo.slice(0, i) : limpo;
}

/**
 * marcadoresNoTexto lê os marcadores de um texto, **como o servidor os lê**: `[` com inicial maiúscula
 * é **marcador** (dado), e `[botão: Ver no mapa]` é **diretiva** de quem lê o roteiro, não marcador.
 *
 * É o que liga as duas pontas da tela: a mensagem diz de que dados ela depende, e o texto da escola
 * diz em que mensagens ele aparece. Sem isso, a escola só descobre que a confirmação está parada
 * quando a confirmação não sai.
 */
export function marcadoresNoTexto(texto: string): string[] {
  const achados: string[] = [];
  for (const achado of texto.matchAll(/\[([A-ZÁÂÃÀÉÊÍÓÔÕÚÇ][^[\]]*)\]/g)) {
    const nome = marcadorBase(achado[1] ?? "");
    if (nome !== "" && !achados.includes(nome)) {
      achados.push(nome);
    }
  }
  return achados;
}

/** Os marcadores cujo valor a escola **ainda não escreveu** — e que, por isso, param a mensagem. */
export function marcadoresEmBranco(textosDaEscola: RascunhoDeTextoDaEscola[]): Set<string> {
  return new Set(
    textosDaEscola.filter((t) => t.valor.trim() === "").map((t) => t.marcador),
  );
}

/** Por que uma mensagem não sai — o que a escola ainda pode corrigir na própria tela. */
export type PendenciaDaMensagem =
  | { tipo: "falta_texto_da_escola"; marcador: string }
  | { tipo: "modelo_nao_aprovado" };

/**
 * pendenciasDaMensagem é o que impede o texto de sair, na leitura **do rascunho** — a escola vê o que
 * ainda falta antes de salvar. Duas coisas param uma mensagem, e são de naturezas diferentes:
 *
 * - **marcador vazio não envia** (ADR-024, regra 8): o valor que a escola ainda não escreveu cancela a
 *   mensagem que o usa, em silêncio e não com lacuna;
 * - **`utility` e `marketing` exigem template aprovado** (regra 7): sem a aprovação, o que não sai é a
 *   forma de fora da conversa — dentro dela, o texto do playbook é a mensagem.
 */
export function pendenciasDaMensagem(
  mensagem: RascunhoDeMensagem,
  emBranco: Set<string>,
): PendenciaDaMensagem[] {
  const pendencias: PendenciaDaMensagem[] = [];
  for (const marcador of marcadoresNoTexto(mensagem.texto)) {
    if (emBranco.has(marcador)) {
      pendencias.push({ tipo: "falta_texto_da_escola", marcador });
    }
  }
  if (situacaoDoTemplate(mensagem.categoria, mensagem.templateAprovado).exige && !mensagem.templateAprovado) {
    pendencias.push({ tipo: "modelo_nao_aprovado" });
  }
  return pendencias;
}

/** porQueNaoSai é a frase de cada pendência, com o dado que falta **pelo nome que a escola usa**. */
export function porQueNaoSai(pendencia: PendenciaDaMensagem): string {
  switch (pendencia.tipo) {
    case "falta_texto_da_escola":
      return `Não sai enquanto você não escrever ${assuntoDoMarcador(pendencia.marcador)}.`;
    case "modelo_nao_aprovado":
      return "Fora da conversa ela não sai: o WhatsApp não aprovou o modelo.";
  }
}

/**
 * porQueNaoSaiCurto é a mesma pendência em duas ou três palavras, para o **selo** da linha fechada.
 * Ele é o que faz a lista de cinquenta mensagens dizer o que falta sem abrir cinquenta formulários.
 */
export function porQueNaoSaiCurto(pendencia: PendenciaDaMensagem): string {
  switch (pendencia.tipo) {
    case "falta_texto_da_escola":
      return `falta ${assuntoDoMarcador(pendencia.marcador)}`;
    case "modelo_nao_aprovado":
      return "espera o WhatsApp aprovar";
  }
}
