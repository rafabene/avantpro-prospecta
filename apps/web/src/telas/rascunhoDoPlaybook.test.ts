import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import type { Playbook } from "../api/client";
import {
  MARCADORES_DA_ESCOLA,
  alternativaVazia,
  chaveDeTexto,
  marcadoresEmBranco,
  marcadoresNoTexto,
  pendenciasDaMensagem,
  perguntaVazia,
  playbookDoRascunho,
  porQueNaoSai,
  porQueNaoSaiCurto,
  rascunhoDoPlaybook,
  rascunhoNovo,
  semAcento,
  situacaoDoTemplate,
  type RascunhoDeMensagem,
} from "./rascunhoDoPlaybook";

/**
 * Os testes do que a tela do playbook **transforma**: a leitura do servidor no rascunho do formulário
 * e o rascunho de volta no corpo do `PUT`. É o que a tela não pode errar em silêncio — mandar ao
 * servidor uma alternativa que não existe, ou perder o pin —, e é o que se cobre sem navegador.
 */

/** O playbook como o contrato o entrega: tudo o que o teste não muda fica no valor do seed. */
function playbook(mudanca: Partial<Playbook> = {}): Playbook {
  return {
    avaliacao_idade_min: 3,
    avaliacao_idade_max: 5,
    retorno_meses: 6,
    latitude: null,
    longitude: null,
    link_mapa: "",
    perguntas: [],
    mensagens: [],
    palavras_chave: [],
    numeros_teste: [],
    textos_da_escola: [],
    ...mudanca,
  };
}

describe("rascunhoDoPlaybook", () => {
  it("traduz a leitura para o formulário, e o nulo da coordenada vira vazio", () => {
    const rascunho = rascunhoDoPlaybook(
      playbook({ latitude: -23.5, longitude: -46.6, retorno_meses: 7, palavras_chave: ["BALLET"] }),
    );
    expect(rascunho.retornoMeses).toBe("7");
    expect(rascunho.latitude).toBe("-23.5");
    expect(rascunho.longitude).toBe("-46.6");
    expect(rascunho.palavrasChave).toEqual(["BALLET"]);

    // Sem pin, a coordenada é vazia — e não "0", que seria um ponto no golfo da Guiné.
    const semPin = rascunhoDoPlaybook(playbook());
    expect(semPin.latitude).toBe("");
    expect(semPin.longitude).toBe("");
  });

  it("guarda o `template_aprovado` da leitura, que é o que a linha mostra", () => {
    const rascunho = rascunhoDoPlaybook(
      playbook({
        mensagens: [
          { nome: "retomar_visita", texto: "oi", categoria: "utility", exige_template: true, template_aprovado: true },
          { nome: "boas_vindas", texto: "olá", categoria: "service", exige_template: false, template_aprovado: false },
        ],
      }),
    );
    expect(rascunho.mensagens.map((m) => m.templateAprovado)).toEqual([true, false]);
  });
});

describe("playbookDoRascunho", () => {
  it("o vazio da coordenada volta como nulo, e as duas preenchidas como número", () => {
    const semPin = playbookDoRascunho(rascunhoDoPlaybook(playbook()));
    expect(semPin.latitude).toBeNull();
    expect(semPin.longitude).toBeNull();

    const comPin = playbookDoRascunho(
      rascunhoDoPlaybook(playbook({ latitude: -23.5, longitude: -46.6 })),
    );
    expect(comPin.latitude).toBe(-23.5);
    expect(comPin.longitude).toBe(-46.6);
  });

  it("não envia os derivados da leitura: `exige_template` e `template_aprovado` ficam de fora", () => {
    const corpo = playbookDoRascunho(
      rascunhoDoPlaybook(
        playbook({
          mensagens: [
            { nome: "retomar_visita", texto: "oi", categoria: "utility", exige_template: true, template_aprovado: true },
          ],
        }),
      ),
    );
    expect(corpo.mensagens).toEqual([{ nome: "retomar_visita", texto: "oi", categoria: "utility" }]);
  });

  it("a alternativa só sai para a lista fixa: o derivado não se copia, e a aberta não tem", () => {
    // O rascunho traz alternativas de uma pergunta que deixou de ser lista fixa — a tela as limpa, mas
    // o PUT não pode confiar nisso: o que sai é o que o contrato espera.
    const rascunho = rascunhoDoPlaybook(
      playbook({
        perguntas: [
          {
            ordem: 1,
            nome: "q_horario",
            texto: "Qual horário?",
            tipo_resposta: "fechada",
            fonte_alternativas: "turmas",
            alternativas: [{ escolha_id: "sobra", ordem: 1, rotulo: "Sobra" }],
          },
          {
            ordem: 2,
            nome: "q_experiencia",
            texto: "Já fez?",
            tipo_resposta: "fechada",
            fonte_alternativas: "lista_fixa",
            alternativas: [
              { escolha_id: "sim", ordem: 1, rotulo: "Sim" },
              { escolha_id: "nao", ordem: 2, rotulo: "Não" },
            ],
          },
        ],
      }),
    );
    const corpo = playbookDoRascunho(rascunho);
    expect(corpo.perguntas[0]!.alternativas).toEqual([]);
    expect(corpo.perguntas[1]!.alternativas).toEqual([
      { escolha_id: "sim", ordem: 1, rotulo: "Sim" },
      { escolha_id: "nao", ordem: 2, rotulo: "Não" },
    ]);
  });

  it("a alternativa não declara ordem própria: ela sai da posição na tela", () => {
    const rascunho = rascunhoDoPlaybook(
      playbook({
        perguntas: [
          {
            ordem: 3,
            nome: "q_experiencia",
            texto: "Já fez?",
            tipo_resposta: "fechada",
            fonte_alternativas: "lista_fixa",
            alternativas: [
              { escolha_id: "sim", ordem: 9, rotulo: "Sim" },
              { escolha_id: "nao", ordem: 9, rotulo: "Não" },
            ],
          },
        ],
      }),
    );
    expect(playbookDoRascunho(rascunho).perguntas[0]!.alternativas.map((a) => a.ordem)).toEqual([1, 2]);
  });

  it("a pergunta aberta vai sem fonte; a fechada sem fonte escolhida vai com nulo, e o servidor recusa", () => {
    const rascunho = rascunhoDoPlaybook(
      playbook({
        perguntas: [
          { ordem: 1, nome: "q_nome", texto: "Nome?", tipo_resposta: "aberta", fonte_alternativas: null, alternativas: [] },
          { ordem: 2, nome: "q_x", texto: "X?", tipo_resposta: "fechada", fonte_alternativas: null, alternativas: [] },
        ],
      }),
    );
    const corpo = playbookDoRascunho(rascunho);
    expect(corpo.perguntas[0]!.fonte_alternativas).toBeNull();
    expect(corpo.perguntas[1]!.fonte_alternativas).toBeNull();
  });

  it("a ida e a volta preservam o roteiro (fora os derivados da leitura)", () => {
    const original = playbook({
      retorno_meses: 6,
      palavras_chave: ["BALLET", "JAZZ"],
      numeros_teste: ["+5511900000000"],
      perguntas: [
        {
          ordem: 1,
          nome: "q_experiencia",
          texto: "Já fez aula?",
          tipo_resposta: "fechada",
          fonte_alternativas: "lista_fixa",
          alternativas: [
            { escolha_id: "sim", ordem: 1, rotulo: "Sim, já fez" },
            { escolha_id: "nao", ordem: 2, rotulo: "Não" },
          ],
        },
      ],
      mensagens: [{ nome: "boas_vindas", texto: "Olá!", categoria: "service" }],
      textos_da_escola: [{ marcador: "ESCOLA", valor: "" }],
    });
    const corpo = playbookDoRascunho(rascunhoDoPlaybook(original));
    expect(corpo.perguntas).toEqual(original.perguntas);
    expect(corpo.mensagens).toEqual(original.mensagens);
    expect(corpo.textos_da_escola).toEqual(original.textos_da_escola);
    expect(corpo.palavras_chave).toEqual(original.palavras_chave);
    expect(corpo.numeros_teste).toEqual(original.numeros_teste);
  });
});

describe("a ordem e a chave, que a escola não digita", () => {
  it("a ordem da pergunta sai da posição na tela: reordenar é mover, não digitar número", () => {
    // O rascunho não tem `ordem`: a ordem **é** a posição na lista. O servidor conta a lista como ela
    // foi enviada, e é por isso que a posição que a escola vê é a que o servidor grava.
    const rascunho = rascunhoDoPlaybook(
      playbook({
        perguntas: [
          { ordem: 7, nome: "q_horario", texto: "Qual horário?", tipo_resposta: "aberta", fonte_alternativas: null, alternativas: [] },
          { ordem: 2, nome: "q_nome", texto: "E o nome?", tipo_resposta: "aberta", fonte_alternativas: null, alternativas: [] },
        ],
      }),
    );
    expect(rascunho.perguntas.map((q) => q.nome)).toEqual(["q_horario", "q_nome"]);
    expect(rascunho.perguntas.map((q) => q as unknown as { ordem?: number }).every((q) => q.ordem === undefined)).toBe(
      true,
    );
    // A ordem do corpo é a da tela — 1 e 2 —, e não os 7 e 2 que a leitura trazia.
    expect(playbookDoRascunho(rascunho).perguntas.map((q) => q.ordem)).toEqual([1, 2]);
  });

  it("a pergunta nova nasce com uma chave derivada do texto, e a existente é preservada", () => {
    const rascunho = rascunhoDoPlaybook(
      playbook({
        perguntas: [
          { ordem: 1, nome: "q_nome", texto: "E o nome?", tipo_resposta: "aberta", fonte_alternativas: null, alternativas: [] },
        ],
      }),
    );
    // A escola escreve uma pergunta nova: o `nome` dela nasce do texto, em `[a-z0-9_]`.
    const nova = { ...perguntaVazia(), texto: "Qual é a idade de quem vai dançar?" };
    const corpo = playbookDoRascunho({ ...rascunho, perguntas: [...rascunho.perguntas, nova] });
    expect(corpo.perguntas[0]!.nome).toBe("q_nome");
    expect(corpo.perguntas[1]!.nome).toBe("q_qual_e_a_idade_de_quem_vai_dancar");
    expect(corpo.perguntas[1]!.nome).toMatch(/^[a-z0-9_]+$/);
  });

  it("a chave derivada é um slug em `[a-z0-9_]`: minúscula, sem acento e sem pontuação", () => {
    expect(chaveDeTexto("Qual é a idade de quem vai dançar?")).toBe("qual_e_a_idade_de_quem_vai_dancar");
    expect(chaveDeTexto("Aula experimental — turmas de Ballet/Jazz!")).toBe(
      "aula_experimental_turmas_de_ballet_jazz",
    );
    // Sem texto não há chave: quem decide o que fazer é o chamador (o posicional).
    expect(chaveDeTexto("", "q_")).toBe("");
    expect(chaveDeTexto("Já fez?", "q_")).toBe("q_ja_fez");
    // `semAcento` é a forma de trabalho da busca da tela e do casamento da palavra-chave no servidor.
    expect(semAcento("Ação, Ballet")).toBe("acao, ballet");
  });

  it("o texto em branco e o texto repetido também ganham chave: o contrato a exige, e ela é única", () => {    const rascunho = rascunhoDoPlaybook(playbook());
    const corpo = playbookDoRascunho({
      ...rascunho,
      perguntas: [
        perguntaVazia(),
        { ...perguntaVazia(), texto: "Já fez aula?" },
        { ...perguntaVazia(), texto: "Já fez aula?" },
      ],
    });
    // Sem texto, a chave é posicional; com o mesmo texto duas vezes, a segunda ganha sufixo.
    expect(corpo.perguntas.map((q) => q.nome)).toEqual(["q_1", "q_ja_fez_aula", "q_ja_fez_aula_2"]);
  });

  it("o `escolha_id` da alternativa nova nasce do rótulo, e o existente é preservado", () => {
    const rascunho = rascunhoDoPlaybook(
      playbook({
        perguntas: [
          {
            ordem: 1,
            nome: "q_experiencia",
            texto: "Já fez?",
            tipo_resposta: "fechada",
            fonte_alternativas: "lista_fixa",
            alternativas: [{ escolha_id: "sim", ordem: 1, rotulo: "Sim, já fez" }],
          },
        ],
      }),
    );
    const pergunta = {
      ...rascunho.perguntas[0]!,
      alternativas: [...rascunho.perguntas[0]!.alternativas, alternativaVazia()],
    };
    // A alternativa nova ainda não tem rótulo: a chave é posicional, e o servidor a recusa no campo.
    expect(playbookDoRascunho({ ...rascunho, perguntas: [pergunta] }).perguntas[0]!.alternativas).toEqual([
      { escolha_id: "sim", ordem: 1, rotulo: "Sim, já fez" },
      { escolha_id: "opcao_2", ordem: 2, rotulo: "" },
    ]);
  });
});

describe("os marcadores, que ligam as duas pontas da tela", () => {
  it("lê os marcadores como o servidor os lê: sem a diretiva de botão, e sem o índice da ocorrência", () => {
    expect(marcadoresNoTexto("Ficamos em [ENDEREÇO]. A aula dura [DURAÇÃO].")).toEqual(["ENDEREÇO", "DURAÇÃO"]);
    // `[botão: Ver no mapa]` é anotação de leitura, e não marcador — o `b` minúsculo o separa.
    expect(marcadoresNoTexto("Te esperamos 😊\n\n[botão: Ver no mapa]")).toEqual([]);
    // O número no fim é da ocorrência: `[DIA E HORÁRIO 2]` é `DIA E HORÁRIO`.
    expect(marcadoresNoTexto("[DIA E HORÁRIO 1] e [DIA E HORÁRIO 2]")).toEqual(["DIA E HORÁRIO"]);
    expect(marcadoresNoTexto("")).toEqual([]);
  });

  it("acha o que falta escrever, e ignora o que já está escrito", () => {
    const emBranco = marcadoresEmBranco([
      { marcador: "ENDEREÇO", valor: "" },
      { marcador: "DURAÇÃO", valor: "   " },
      { marcador: "ESCOLA", valor: "Escola Piloto" },
    ]);
    expect([...emBranco].sort()).toEqual(["DURAÇÃO", "ENDEREÇO"]);
  });
});

describe("o que impede uma mensagem de sair", () => {
  const mensagem = (mudanca: Partial<RascunhoDeMensagem> = {}): RascunhoDeMensagem => ({
    nome: "confirmacao",
    texto: "Endereço: [ENDEREÇO].",
    categoria: "service",
    templateAprovado: false,
    ...mudanca,
  });

  it("o marcador em branco para a mensagem, e é dito com o nome que a escola usa", () => {
    const pendencias = pendenciasDaMensagem(mensagem(), new Set(["ENDEREÇO"]));
    expect(pendencias).toEqual([{ tipo: "falta_texto_da_escola", marcador: "ENDEREÇO" }]);
    // A frase fala do dado, e não do marcador em caixa alta — e a forma curta é o selo da linha
    // fechada: é ela que faz cinquenta mensagens caberem numa página.
    expect(porQueNaoSai(pendencias[0]!)).toBe("Não sai enquanto você não escrever o endereço.");
    expect(porQueNaoSaiCurto(pendencias[0]!)).toBe("falta o endereço");
  });

  it("`service` sem aprovação não é pendência: ele sai dentro da conversa", () => {
    expect(pendenciasDaMensagem(mensagem(), new Set())).toEqual([]);
  });

  it("`utility` e `marketing` sem aprovação não saem fora da conversa", () => {
    const utility = pendenciasDaMensagem(mensagem({ categoria: "utility" }), new Set());
    expect(utility).toEqual([{ tipo: "modelo_nao_aprovado" }]);
    expect(porQueNaoSai(utility[0]!)).toMatch(/WhatsApp não aprovou/);
    expect(porQueNaoSaiCurto(utility[0]!)).toBe("espera o WhatsApp aprovar");
    // Com a aprovação, some.
    expect(pendenciasDaMensagem(mensagem({ categoria: "marketing", templateAprovado: true }), new Set())).toEqual([]);
  });

  it("as duas pendências convivem, e a ordem é a de quem lê: o dado que falta, e a aprovação", () => {
    const pendencias = pendenciasDaMensagem(
      mensagem({ categoria: "utility", texto: "Ficamos em [ENDEREÇO] e a aula dura [DURAÇÃO]." }),
      new Set(["ENDEREÇO", "DURAÇÃO"]),
    );
    expect(pendencias.map((p) => p.tipo)).toEqual([
      "falta_texto_da_escola",
      "falta_texto_da_escola",
      "modelo_nao_aprovado",
    ]);
  });
});

describe("situacaoDoTemplate", () => {
  it("`service` não exige template, e o que o canal aprovou não conta para ele", () => {
    expect(situacaoDoTemplate("service", true)).toEqual({ exige: false, aprovado: false });
    expect(situacaoDoTemplate("service", false)).toEqual({ exige: false, aprovado: false });
  });

  it("`utility` e `marketing` exigem, e a aprovação é a que o canal informou", () => {
    expect(situacaoDoTemplate("utility", true)).toEqual({ exige: true, aprovado: true });
    expect(situacaoDoTemplate("utility", false)).toEqual({ exige: true, aprovado: false });
    expect(situacaoDoTemplate("marketing", true)).toEqual({ exige: true, aprovado: true });
    expect(situacaoDoTemplate("marketing", false)).toEqual({ exige: true, aprovado: false });
  });
});

describe("o playbook novo (o 404)", () => {
  it("começa com a configuração inicial e os marcadores da escola, todos vazios", () => {
    const rascunho = rascunhoNovo();
    expect(rascunho.perguntas).toEqual([]);
    expect(rascunho.mensagens).toEqual([]);
    expect(rascunho.palavrasChave).toEqual([]);
    expect(rascunho.numerosTeste).toEqual([]);
    expect(rascunho.textosDaEscola).toHaveLength(MARCADORES_DA_ESCOLA.length);
    expect(rascunho.textosDaEscola.every((t) => t.valor === "")).toBe(true);
    // A configuração inicial é válida: o servidor a aceita, e é o ponto de partida da escola.
    const corpo = playbookDoRascunho(rascunho);
    expect(corpo.retorno_meses).toBeGreaterThan(0);
    expect(corpo.avaliacao_idade_max).toBeGreaterThanOrEqual(corpo.avaliacao_idade_min);
  });

  it("os marcadores são os do contrato, na ordem em que a escola os preenche", () => {
    // O vocabulário é do produto, e a tela o espelha. Este teste é o que impede o espelho de divergir:
    // marcador novo no contrato sem entrar aqui apareceria como campo em branco quando a escola não
    // tivesse playbook — e o servidor recusaria o que ela salvasse.
    const contrato = readFileSync(new URL("../../../../packages/contracts/openapi.yaml", import.meta.url), "utf8");
    const depoisDeTextoDaEscola = contrato.split(/^ {4}TextoDaEscola:$/m)[1] ?? "";
    const blocoDoMarcador = depoisDeTextoDaEscola.split(/^ {8}marcador:$/m)[1] ?? "";
    const enumDoMarcador = blocoDoMarcador.split(/^ {10}x-enum-varnames:$/m)[0] ?? "";
    const doContrato = [...enumDoMarcador.matchAll(/^ {12}- (.+)$/gm)].map((m) => m[1]!.trim());
    // Uma leitura que não acha nada passaria vazia, e é pior que não existir.
    expect(doContrato.length).toBeGreaterThan(5);
    expect(MARCADORES_DA_ESCOLA).toEqual(doContrato);
  });
});
