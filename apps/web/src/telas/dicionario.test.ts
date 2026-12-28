import { describe, expect, it } from "vitest";
import { ROTULO_DO_ESTADO, esperaDesde, rotuloDaAcao, rotuloDoAlvo, rotuloDoDetalhe } from "./dicionario";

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

  it("rotula o caminho pedido e a conta sondada", () => {
    expect(rotuloDoAlvo("forbidden", null, "/api/v1/users")).toBe("caminho /api/v1/users");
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
