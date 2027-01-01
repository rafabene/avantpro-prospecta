import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import type { Mensagem, Pendencia } from "../api/client";
import {
  ROTULO_DA_CATEGORIA,
  ROTULO_DO_ESTADO,
  ROTULO_DO_MOTIVO,
  DIAS_DA_SEMANA,
  ROTULO_DO_DIA_DA_SEMANA,
  CATEGORIAS_DE_ENVIO,
  FONTES_DE_ALTERNATIVAS,
  GRUPO_DAS_DESCONHECIDAS,
  GRUPOS_DE_MENSAGENS,
  GRUPOS_DE_TEXTO_DA_ESCOLA,
  MENSAGENS_DO_ROTEIRO,
  ONDE_NASCEM_AS_ALTERNATIVAS,
  O_QUE_A_CATEGORIA_SIGNIFICA,
  ROTULO_DA_CATEGORIA_DE_ENVIO,
  ROTULO_DA_FONTE_DE_ALTERNATIVAS,
  ROTULO_DO_TIPO_DE_RESPOSTA,
  TEXTOS_DA_ESCOLA,
  TIPOS_DE_RESPOSTA,
  autorDaMensagem,
  agruparPorTipo,
  caminhoDoAlvo,
  dinheiro,
  esperaDesde,
  esperaUtil,
  grupoDaMensagem,
  horaDoFimParaMinutos,
  horaParaMinutos,
  marcasDaMensagem,
  minutosParaHora,
  oQueAconteceNoEnvio,
  perguntaDoMarcador,
  posicoesDasFaixas,
  quandoSai,
  rotuloDaAcao,
  rotuloDaMensagem,
  rotuloDoAlvo,
  rotuloDoCaminho,
  rotuloDoTipoDePendencia,
  restanteDaJanela,
  rotuloDoDetalhe,
  textoDaMensagem,
} from "./dicionario";
import { MARCADORES_DA_ESCOLA } from "./rascunhoDoPlaybook";

describe("rotuloDoDetalhe", () => {
  it("traduz o código da reação, que é nosso", () => {
    expect(rotuloDoDetalhe("reaction")).toBe("Reação adicionada");
    expect(rotuloDoDetalhe("reaction_removed")).toBe("Reação removida");
  });

  it("diz que quem agiu foi o comando de operação, e não a API", () => {
    // O comando de bootstrap grava `bootstrap` / `operacao`; sozinho, ninguém lê isso como
    // "não passou pela API".
    expect(rotuloDoDetalhe("bootstrap")).toBe("pelo comando de operação");
    expect(rotuloDoDetalhe("operacao")).toBe("pelo comando de operação");
  });

  it("traduz os dois papéis da troca pelo mesmo dicionário da tela", () => {
    expect(rotuloDoDetalhe("professora → admin")).toBe("Professora → Administrador");
    expect(rotuloDoDetalhe("atendente → professora")).toBe("Atendente → Professora");
  });

  it("deixa o evento do provedor como veio: é vocabulário dele", () => {
    const doProvedor = "PARTNER_REMOVED PRIMARY_INACTIVITY, iniciado por SYSTEM";
    expect(rotuloDoDetalhe(doProvedor)).toBe(doProvedor);
  });

  it("mostra o e-mail do usuário que o detalhe guarda pelo id, e o valor gravado sem ele", () => {
    const dono = "0190a000-0000-7000-8000-000000000003";
    expect(rotuloDoDetalhe(dono, "ana@escola.test")).toBe("ana@escola.test");
    // Usuário que não se resolve: o detalhe fica o que foi gravado, e a linha não quebra.
    expect(rotuloDoDetalhe(dono, null)).toBe(dono);
  });

  it("vazio vira travessão, não linha em branco", () => {
    expect(rotuloDoDetalhe("")).toBe("—");
  });
});

describe("rotuloDoAlvo", () => {
  it("prefere o e-mail quando o alvo é usuário", () => {
    expect(rotuloDoAlvo("user_deactivated", "ana@escola.test", "0f3b6e5c")).toBe("ana@escola.test");
  });

  it("rotula o recurso pedido e a conta sondada", () => {
    // O alvo da negativa é o caminho da API; a tela o diz pelo **recurso**, e não pela rota.
    expect(rotuloDoAlvo("forbidden", null, "/api/v1/users")).toBe("Usuários");
    expect(rotuloDoAlvo("login_failed", null, "alguem@escola.test")).toBe("conta alguem@escola.test");
  });

  it("rotula a conversa das ações de posse", () => {
    expect(rotuloDoAlvo("conversation_claimed", null, "0190a000")).toBe("conversa 0190a000");
    expect(rotuloDoAlvo("conversation_claim_expired", null, "0190a000")).toBe("conversa 0190a000");
  });

  it("sem alvo vira travessão", () => {
    expect(rotuloDoAlvo("login_succeeded", null, "")).toBe("—");
  });
});

describe("caminhoDoAlvo", () => {
  it("leva à conversa nas ações de conversa", () => {
    // Nas ações de conversa o alvo é o id dela, e é o mesmo que a rota da conversa pede.
    expect(caminhoDoAlvo("conversation_claimed", "0190a000-0000-7000-8000-000000000003")).toBe(
      "/conversas/0190a000-0000-7000-8000-000000000003",
    );
    expect(caminhoDoAlvo("conversation_claim_expired", "0190a000")).toBe("/conversas/0190a000");
  });

  it("não leva a lugar nenhum quando o alvo não tem tela", () => {
    // O caminho pedido, a conta sondada e o wamid da mensagem: a linha fica texto.
    expect(caminhoDoAlvo("forbidden", "/api/v1/users")).toBeNull();
    expect(caminhoDoAlvo("login_failed", "alguem@escola.test")).toBeNull();
    expect(caminhoDoAlvo("message_edited", "wamid.abc")).toBeNull();
    expect(caminhoDoAlvo("user_deactivated", "ana@escola.test")).toBeNull();
  });

  it("leva à conversa nas ações de mensagem, pela conversa resolvida na leitura", () => {
    // O alvo continua sendo o wamid, mas a linha leva até a conversa que o resolveu.
    const conversa = "0190a000-0000-7000-8000-000000000003";
    expect(caminhoDoAlvo("message_edited", "wamid.abc", conversa)).toBe(`/conversas/${conversa}`);
    expect(caminhoDoAlvo("message_revoked", "wamid.abc", conversa)).toBe(`/conversas/${conversa}`);
    expect(caminhoDoAlvo("message_reacted", "wamid.abc", conversa)).toBe(`/conversas/${conversa}`);
  });

  it("não linka a mensagem sem a conversa: a linha antiga fica texto", () => {
    // Mensagem que não é mais nossa, ou linha gravada antes da resolução: sem conversa, sem link.
    expect(caminhoDoAlvo("message_edited", "wamid.abc", null)).toBeNull();
    expect(caminhoDoAlvo("message_edited", "wamid.abc", "")).toBeNull();
  });

  it("sem alvo não leva a lugar nenhum", () => {
    expect(caminhoDoAlvo("conversation_claimed", "")).toBeNull();
  });
});

describe("rotuloDaAcao", () => {
  it("cai no próprio código quando a ação ainda não tem rótulo", () => {
    expect(rotuloDaAcao("user_created")).toBe("Usuário criado");
    expect(rotuloDaAcao("acao_nova")).toBe("acao_nova");
  });

  it("não diz 'pelo admin' onde a reemissão também vem da operação", () => {
    expect(rotuloDaAcao("user_password_reset")).toBe("Senha redefinida");
  });
});

describe("esperaDesde", () => {
  const agora = new Date("2026-12-28T15:00:00Z");

  it("conta em minutos, horas e dias, e usa o maior cabível", () => {
    expect(esperaDesde("2026-12-28T14:50:00Z", agora)).toBe("há 10 minutos");
    expect(esperaDesde("2026-12-28T12:00:00Z", agora)).toBe("há 3 horas");
    expect(esperaDesde("2026-12-26T15:00:00Z", agora)).toBe("há 2 dias");
  });

  it("o minuto ainda em curso não vira 'há 0 minutos'", () => {
    expect(esperaDesde("2026-12-28T14:59:40Z", agora)).toBe("agora");
  });

  it("sem início de espera — conversa em atendimento — o valor é travessão", () => {
    expect(esperaDesde(null, agora)).toBe("—");
    expect(esperaDesde(undefined, agora)).toBe("—");
  });
});

describe("ROTULO_DO_ESTADO", () => {
  it("traduz os quatro estados da conversa, nunca o valor cru", () => {
    expect(ROTULO_DO_ESTADO.aguardando_humano).toBe("Aguardando atendimento");
    expect(ROTULO_DO_ESTADO.humano).toBe("Em atendimento");
    expect(ROTULO_DO_ESTADO.encerrada).toBe("Encerrada");
    expect(ROTULO_DO_ESTADO.bot).toBe("Com o bot");
  });
});

describe("a thread da conversa", () => {
  const contato = "Carla Souza";

  /** A mensagem como o contrato a entrega: tudo o que não importa fica nulo. */
  function mensagem(mudanca: Partial<Mensagem>): Mensagem {
    return {
      id: "0190a000-0000-7000-8000-000000000001",
      direcao: "entrada",
      origem: null,
      autor: null,
      tipo: "texto",
      corpo: "oi",
      midia: null,
      template: null,
      status: null,
      responde_a: null,
      ocorrida_em: "2026-12-28T15:00:00Z",
      editada_em: null,
      apagada_em: null,
      reacao: null,
      ...mudanca,
    };
  }

  const equipe = { id: "0190a000-0000-7000-8000-000000000002", email: "ana@escola.test" };

  it("nomeia quem escreveu: o contato na entrada, o e-mail na nossa, o app e o bot no resto", () => {
    expect(autorDaMensagem(mensagem({}), contato)).toBe(contato);
    expect(autorDaMensagem(mensagem({ direcao: "saida", origem: "api", autor: equipe }), contato)).toBe(
      "ana@escola.test",
    );
    expect(autorDaMensagem(mensagem({ direcao: "saida", origem: "app" }), contato)).toBe("pelo app do WhatsApp");
    // Sem autor na nossa saída, quem escreveu foi o bot — é o que a ausência de autor diz.
    expect(autorDaMensagem(mensagem({ direcao: "saida", origem: "api" }), contato)).toBe("pelo bot");
  });

  it("mostra o texto, o marcador do anexo, o apagado e o que o canal não soube entregar", () => {
    expect(textoDaMensagem(mensagem({ corpo: "Bom dia!" }))).toBe("Bom dia!");
    expect(
      textoDaMensagem(mensagem({ corpo: null, tipo: "imagem", midia: { tipo: "imagem", nome: "foto.jpg", legenda: "a turma" } })),
    ).toBe("Imagem: foto.jpg — a turma");
    expect(textoDaMensagem(mensagem({ apagada_em: "2026-12-28T15:05:00Z", corpo: null }))).toBe(
      "Mensagem apagada pelo contato.",
    );
    expect(textoDaMensagem(mensagem({ tipo: "nao_suportado", corpo: null }))).toBe(
      "O canal não entregou esta mensagem.",
    );
    expect(textoDaMensagem(mensagem({ tipo: "localizacao", corpo: null }))).toBe("Mensagem sem conteúdo.");
  });

  it("marca a entrega nossa e o que o contato fez com a mensagem", () => {
    expect(marcasDaMensagem(mensagem({ direcao: "saida", origem: "api", status: "entregue" }))).toEqual(["Entregue"]);
    expect(
      marcasDaMensagem(
        mensagem({
          editada_em: "2026-12-28T15:10:00Z",
          reacao: { emoji: "👍", em: "2026-12-28T15:11:00Z" },
        }),
      ),
    ).toEqual(["editada pelo contato", "reagiu com 👍"]);
    // A entrada não tem entrega a mostrar.
    expect(marcasDaMensagem(mensagem({}))).toEqual([]);
  });
});

describe("o compositor", () => {
  it("formata o custo do template em reais, e o sem preço como travessão", () => {
    // O `Intl` separa com espaço **não separável** (U+00A0), que é o certo: "R$ 0,35" não quebra
    // entre o símbolo e o número. O escape no teste é o que torna isso visível.
    expect(dinheiro(35)).toBe("R$\u00A00,35");
    expect(dinheiro(8)).toBe("R$\u00A00,08");
    expect(dinheiro(1250)).toBe("R$\u00A012,50");
    // Sem preço configurado a tela não inventa valor (ADR-001).
    expect(dinheiro(null)).toBe("—");
    expect(dinheiro(undefined)).toBe("—");
  });

  it("conta o que resta da janela de mensagem livre no formato curto da tela", () => {
    const agora = new Date("2026-12-28T15:00:00Z");
    const daqui = (minutos: number) => new Date(agora.getTime() + minutos * 60_000).toISOString();
    expect(restanteDaJanela(daqui(12), agora)).toBe("12 min");
    expect(restanteDaJanela(daqui(60), agora)).toBe("1 h");
    expect(restanteDaJanela(daqui(105), agora)).toBe("1 h 45 min");
    expect(restanteDaJanela(daqui(60 * 30), agora)).toBe("1 d");
    expect(restanteDaJanela(daqui(-1), agora)).toBe("fechando agora");
    expect(restanteDaJanela(null, agora)).toBe("sem prazo conhecido");
  });

  it("traduz a categoria do template, que é o que decide o custo", () => {
    expect(ROTULO_DA_CATEGORIA.marketing).toBe("Marketing");
    expect(ROTULO_DA_CATEGORIA.utilidade).toBe("Utilidade");
    expect(ROTULO_DA_CATEGORIA.autenticacao).toBe("Autenticação");
    expect(ROTULO_DA_CATEGORIA.outra).toBe("Outra");
    // O motivo do template que não sai é frase, e não código.
    expect(ROTULO_DO_MOTIVO.sem_opt_in).toBe("o contato ainda não aceitou receber ofertas");
  });
});

describe("rotuloDoCaminho", () => {
  it("nomeia o recurso pelo segmento da API, em qualquer profundidade", () => {
    expect(rotuloDoCaminho("/api/v1/users")).toBe("Usuários");
    expect(rotuloDoCaminho("/api/v1/users/me")).toBe("Usuários");
    expect(rotuloDoCaminho("/api/v1/conversas/0190a000/assumir")).toBe("Conversa");
  });

  it("cai no caminho cru quando não conhece o recurso", () => {
    expect(rotuloDoCaminho("/api/v1/desconhecido")).toBe("caminho /api/v1/desconhecido");
    expect(rotuloDoCaminho("/health/live")).toBe("caminho /health/live");
  });

  it("cobre todo recurso de /api/v1 do contrato", () => {
    // O mapa é um segundo lugar a acompanhar as rotas: recurso novo sem nome aparece cru na trilha,
    // e é este teste que denuncia. O contrato é a fonte das rotas.
    const contrato = readFileSync(
      new URL("../../../../packages/contracts/openapi.yaml", import.meta.url),
      "utf8",
    );
    const recursos = new Set([...contrato.matchAll(/^ {2}\/api\/v1\/([^/:{}\s]+)/gm)].map((m) => m[1]));
    // Se o contrato mudar de forma (ou este regex quebrar), o teste falha aqui em vez de passar
    // vazio: uma cobertura que não lê nada é pior que não existir.
    expect(recursos.size).toBeGreaterThan(5);
    const semNome = [...recursos].filter((recurso) =>
      rotuloDoCaminho(`/api/v1/${recurso}`).startsWith("caminho "),
    );
    expect(semNome, `recurso de /api/v1 sem nome no dicionário: ${semNome.join(", ")}`).toEqual([]);
  });
});

describe("as pendências", () => {
  /** A pendência como o contrato a entrega: o tipo e o id bastam para agrupar, o resto é da tela. */
  function pendencia(mudanca: Partial<Pendencia> = {}): Pendencia {
    return {
      id: "sla_estourando:0190a000-0000-7000-8000-000000000001",
      tipo: "sla_estourando",
      acao: "assumir",
      o_que_fazer: "Assumir a conversa",
      espera_util_segundos: 35 * 60,
      conversa: {
        id: "0190a000-0000-7000-8000-000000000001",
        contato: { id: "0190a000-0000-7000-8000-000000000002", nome: "Ana Prado", telefone: "+5511900000001" },
        estado: "aguardando_humano",
      },
      ...mudanca,
    };
  }

  it("traduz o tipo, e o desconhecido cai no próprio código, como a ação da trilha", () => {
    expect(rotuloDoTipoDePendencia("sla_estourando")).toBe("SLA estourando");
    // O `tipo` é catálogo aberto: tipo novo entra como valor novo, e a tela não quebra por isso.
    expect(rotuloDoTipoDePendencia("tipo_novo_do_f0_7")).toBe("tipo_novo_do_f0_7");
  });

  it("formata a espera útil que o servidor calculou, no formato curto da tela", () => {
    expect(esperaUtil(35 * 60)).toBe("35 min");
    expect(esperaUtil(60 * 60)).toBe("1 h");
    expect(esperaUtil(90 * 60)).toBe("1 h 30 min");
    expect(esperaUtil(24 * 60 * 60)).toBe("1 d");
    expect(esperaUtil(26 * 60 * 60)).toBe("1 d 2 h");
    // Menos de um minuto não vira "0 min": a espera útil só aparece acima dos 20 min, mas a função
    // não mente para o caso de borda.
    expect(esperaUtil(30)).toBe("menos de 1 min");
  });

  it("agrupa por tipo preservando a ordem do servidor — a gravidade é dele, e não da tela", () => {
    const antiga = pendencia({ id: "sla_estourando:a" });
    const nova = pendencia({ id: "sla_estourando:b" });
    const outroTipo = pendencia({ id: "outro:c", tipo: "outro" });

    // O servidor manda a maior espera útil primeiro; a tela não reordena, só agrupa.
    const grupos = agruparPorTipo([antiga, nova, outroTipo]);

    // A ordem dos grupos é a da primeira aparição do tipo, e a ordem de dentro é a do servidor.
    expect(grupos.map((grupo) => grupo.tipo)).toEqual(["sla_estourando", "outro"]);
    expect(grupos.map((grupo) => grupo.itens.map((item) => item.id))).toEqual([
      ["sla_estourando:a", "sla_estourando:b"],
      ["outro:c"],
    ]);
  });

  it("junta o mesmo tipo ainda que ele venha intercalado: o grupo é por tipo, não por vizinhança", () => {
    const sla1 = pendencia({ id: "sla_estourando:a" });
    const outro = pendencia({ id: "outro:b", tipo: "outro" });
    const sla2 = pendencia({ id: "sla_estourando:c" });

    const grupos = agruparPorTipo([sla1, outro, sla2]);

    expect(grupos.map((grupo) => grupo.tipo)).toEqual(["sla_estourando", "outro"]);
    expect(grupos.map((grupo) => grupo.itens.map((item) => item.id))).toEqual([
      ["sla_estourando:a", "sla_estourando:c"],
      ["outro:b"],
    ]);
  });

  it("sem pendências, não há grupo — o vazio é ausência de grupo, e não um grupo vazio", () => {
    expect(agruparPorTipo([])).toEqual([]);
  });
});

describe("os helpers da política da escola", () => {
  it("traduz minutos e hora nos dois sentidos", () => {
    expect(minutosParaHora(0)).toBe("00:00");
    expect(minutosParaHora(510)).toBe("08:30");
    expect(horaParaMinutos("08:30")).toBe(510);
    expect(horaParaMinutos("00:00")).toBe(0);
  });

  it("lê a meia-noite do fim como 1440 — o input não aceita 24:00", () => {
    expect(minutosParaHora(1440)).toBe("00:00");
    expect(horaDoFimParaMinutos("00:00")).toBe(1440);
    expect(horaDoFimParaMinutos("18:00")).toBe(1080);
  });

  it("a ordem das faixas no PUT é a da tela: segunda primeiro, e a posição dentro do dia", () => {
    const posicoes = posicoesDasFaixas({
      5: [{ inicio: "17:00", fim: "19:00" }],
      1: [
        { inicio: "08:00", fim: "12:00" },
        { inicio: "16:00", fim: "20:00" },
      ],
    });
    expect(posicoes).toEqual([
      { dia: 1, posicao: 0 },
      { dia: 1, posicao: 1 },
      { dia: 5, posicao: 0 },
    ]);
  });

  it("a semana cobre os sete dias, e cada um tem rótulo", () => {
    expect([...DIAS_DA_SEMANA].sort((a, b) => a - b)).toEqual([0, 1, 2, 3, 4, 5, 6]);
    for (const dia of DIAS_DA_SEMANA) {
      expect(ROTULO_DO_DIA_DA_SEMANA[dia]).toBeTruthy();
    }
  });
});

describe("o vocabulário do playbook", () => {
  it("traduz o tipo de resposta e a fonte das alternativas, nunca o valor cru", () => {
    expect(TIPOS_DE_RESPOSTA).toEqual(["aberta", "fechada"]);
    expect(ROTULO_DO_TIPO_DE_RESPOSTA.aberta).toBe("Texto livre");
    expect(ROTULO_DO_TIPO_DE_RESPOSTA.fechada).toBe("Opções para escolher");

    // As quatro fontes do contrato têm rótulo, e a ajuda diz de onde cada uma vem.
    expect(FONTES_DE_ALTERNATIVAS).toEqual(["lista_fixa", "turmas", "modalidades", "objecoes"]);
    expect(ROTULO_DA_FONTE_DE_ALTERNATIVAS.lista_fixa).toBe("A lista que eu escrevo aqui");
    expect(ONDE_NASCEM_AS_ALTERNATIVAS.lista_fixa).toMatch(/escreva abaixo/);
    for (const derivada of ["turmas", "modalidades", "objecoes"] as const) {
      // O derivado diz que **não se edita aqui** — sem isso, a escola procura onde mexer.
      expect(ONDE_NASCEM_AS_ALTERNATIVAS[derivada]).toMatch(/não se editam aqui/);
    }
    // Quem manda na vaga é a turma, e é a turma que a frase nomeia.
    expect(ONDE_NASCEM_AS_ALTERNATIVAS.turmas).toMatch(/turma/);
  });

  it("nomeia a categoria de envio pelo que a escola reconhece, e não pelo nome do provedor", () => {
    expect(CATEGORIAS_DE_ENVIO).toEqual(["service", "utility", "marketing"]);
    expect(ROTULO_DA_CATEGORIA_DE_ENVIO.service).toBe("Só dentro da conversa");
    expect(ROTULO_DA_CATEGORIA_DE_ENVIO.utility).toBe("Aviso que pode chegar depois");
    expect(ROTULO_DA_CATEGORIA_DE_ENVIO.marketing).toBe("Oferta");
    // Nenhum rótulo de tela entrega o valor cru do enum.
    for (const categoria of CATEGORIAS_DE_ENVIO) {
      expect(ROTULO_DA_CATEGORIA_DE_ENVIO[categoria]).not.toBe(categoria);
      expect(O_QUE_A_CATEGORIA_SIGNIFICA[categoria]).toBeTruthy();
    }
  });

  it("o selo diz se a mensagem sai, e por quê — sem falar em `utility`", () => {
    // `service` sai na conversa, e o status do canal não muda isso.
    expect(oQueAconteceNoEnvio("service", true)).toMatch(/Sai dentro da conversa/);
    expect(oQueAconteceNoEnvio("service", false)).toMatch(/Sai dentro da conversa/);
    // `utility`/`marketing` só saem sempre com o modelo aprovado; sem ele, o fora da conversa não sai.
    expect(oQueAconteceNoEnvio("utility", true)).toMatch(/Sai sempre/);
    expect(oQueAconteceNoEnvio("utility", false)).toMatch(/ainda não sai/);
    expect(oQueAconteceNoEnvio("marketing", false)).toMatch(/ainda não sai/);
    for (const frase of [
      oQueAconteceNoEnvio("service", false),
      oQueAconteceNoEnvio("utility", false),
      oQueAconteceNoEnvio("utility", true),
    ]) {
      expect(frase).not.toMatch(/utility|marketing|service|template aprovado/);
    }
  });

  it("dá título e gatilho a **todo** texto do seed — o espelho de `roteiros.md` não pode divergir", () => {
    // O mapa é a única coisa que a tela tem para nomear uma mensagem: chave sem entrada aparece crua
    // (`faq_estacionamento`, que é exatamente o que a escola não reconhece). O seed é a fonte da lista,
    // e é ele que este teste lê — uma mensagem nova no roteiro sem entrada aqui falha aqui.
    const seed = readFileSync(
      new URL("../../../api/internal/store/migrations/0012_seed_do_playbook.sql", import.meta.url),
      "utf8",
    );
    const doSeed = [...seed.matchAll(/v_playbook, '([a-z0-9_]+)', \$txt\$/g)].map((m) => m[1]!);
    // Uma leitura que não acha nada passaria vazia, e é pior que não existir.
    expect(doSeed.length).toBeGreaterThan(30);

    const semEntrada = doSeed.filter((nome) => !MENSAGENS_DO_ROTEIRO[nome]);
    expect(semEntrada, `mensagem do seed sem título e gatilho: ${semEntrada.join(", ")}`).toEqual([]);
    for (const nome of doSeed) {
      expect(rotuloDaMensagem(nome)).not.toBe(nome);
      // Toda mensagem diz **quando** sai: é por aí que a escola a reconhece, e não pela chave.
      expect(quandoSai(nome), `mensagem sem gatilho: ${nome}`).not.toBe("");
      expect(GRUPOS_DE_MENSAGENS).toContain(grupoDaMensagem(nome));
    }
  });

  it("a mensagem que o produto não conhece cai na própria chave, sem quebrar a tela", () => {
    expect(rotuloDaMensagem("mensagem_nova_da_escola")).toBe("mensagem_nova_da_escola");
    expect(quandoSai("mensagem_nova_da_escola")).toBe("");
    expect(grupoDaMensagem("mensagem_nova_da_escola")).toBe(GRUPO_DAS_DESCONHECIDAS);
  });

  it("pergunta pelos nove textos da escola, e cada um num bloco da tela", () => {
    // A cobertura é do **tipo** (`Record<MarcadorDaEscola, ...>` — marcador novo no contrato não
    // compila sem entrada aqui); o que o teste cobra é o resto: pergunta de verdade, exemplo, e um
    // bloco que exista na ordem da tela.
    for (const marcador of MARCADORES_DA_ESCOLA) {
      const entrada = TEXTOS_DA_ESCOLA[marcador];
      expect(entrada, `marcador sem entrada: ${marcador}`).toBeTruthy();
      // É uma pergunta, e não o nome do dado em caixa alta: nenhum rótulo de campo repete o marcador.
      expect(perguntaDoMarcador(marcador)).toMatch(/\?/);
      expect(perguntaDoMarcador(marcador)).not.toBe(marcador);
      expect(entrada!.exemplo).toBeTruthy();
      expect(entrada!.assunto).toBeTruthy();
      expect(GRUPOS_DE_TEXTO_DA_ESCOLA).toContain(entrada!.grupo);
    }
    // A pergunta nunca é o marcador cru: é o que a escola entende.
    expect(perguntaDoMarcador("ESCOLA")).toMatch(/nome da escola/);
    expect(perguntaDoMarcador("DIFERENCIAL")).toMatch(/diferente/);
  });
});
