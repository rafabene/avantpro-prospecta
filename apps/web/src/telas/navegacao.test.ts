import { describe, expect, it } from "vitest";
import { alcanca, menuDe, MENU, SECAO_DA_CONVERSA, SECOES } from "./navegacao";

describe("menuDe", () => {
  it("o admin alcança a casa, as pendências e as telas de administração", () => {
    expect(menuDe("admin").map((secao) => secao.rotulo)).toEqual([
      "Inbox",
      "Pendências",
      "Usuários",
      "Auditoria",
      "Política de atendimento",
      "Playbook",
    ]);
  });

  it("o atendente alcança a inbox e as pendências: os itens de administração não aparecem", () => {
    expect(menuDe("atendente").map((secao) => secao.rotulo)).toEqual(["Inbox", "Pendências"]);
  });

  it("a casa da professora é a tela de boas-vindas, e não a inbox", () => {
    expect(menuDe("professora").map((secao) => secao.rotulo)).toEqual(["Início"]);
  });

  it("sem papel, nada é oferecido", () => {
    expect(menuDe(undefined)).toEqual([]);
  });

  it("a tela da conversa não é item de menu: ela se alcança pela fila", () => {
    expect(MENU).not.toContain(SECAO_DA_CONVERSA);
    expect(menuDe("atendente").map((secao) => secao.caminho)).not.toContain(SECAO_DA_CONVERSA.caminho);
  });
});

describe("alcanca", () => {
  it("é a mesma lista que o menu usa: a seção diz quem entra", () => {
    expect(alcanca("admin", SECOES.usuarios)).toBe(true);
    expect(alcanca("atendente", SECOES.usuarios)).toBe(false);
    expect(alcanca("professora", SECOES.usuarios)).toBe(false);
  });

  it("a inbox é de quem atende, e a casa de boas-vindas é de quem não atende", () => {
    expect(alcanca("admin", SECOES.inbox)).toBe(true);
    expect(alcanca("atendente", SECOES.inbox)).toBe(true);
    expect(alcanca("professora", SECOES.inbox)).toBe(false);

    expect(alcanca("professora", SECOES.inicio)).toBe(true);
    expect(alcanca("atendente", SECOES.inicio)).toBe(false);
  });

  it("as pendências são do atendimento: admin e atendente entram, a professora não", () => {
    expect(alcanca("admin", SECOES.pendencias)).toBe(true);
    expect(alcanca("atendente", SECOES.pendencias)).toBe(true);
    expect(alcanca("professora", SECOES.pendencias)).toBe(false);
  });

  it("a política da escola é configuração do admin: o atendente não a alcança", () => {
    expect(alcanca("admin", SECOES.politica)).toBe(true);
    expect(alcanca("atendente", SECOES.politica)).toBe(false);
    expect(alcanca("professora", SECOES.politica)).toBe(false);
  });

  it("o playbook também é configuração do admin: quem atende não o edita", () => {
    expect(alcanca("admin", SECOES.playbook)).toBe(true);
    expect(alcanca("atendente", SECOES.playbook)).toBe(false);
    expect(alcanca("professora", SECOES.playbook)).toBe(false);
  });

  it("as duas seções da casa apontam para a mesma rota", () => {
    expect(SECOES.inbox.caminho).toBe("/");
    expect(SECOES.inicio.caminho).toBe("/");
  });
});
