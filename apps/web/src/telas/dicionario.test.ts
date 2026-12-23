import { describe, expect, it } from "vitest";
import { rotuloDaAcao, rotuloDoAlvo, rotuloDoDetalhe } from "./dicionario";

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
